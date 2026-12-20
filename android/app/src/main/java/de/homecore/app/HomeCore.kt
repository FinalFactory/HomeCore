@file:Suppress("DEPRECATION")

package de.homecore.app

import android.app.Application
import android.app.NotificationManager
import android.content.Intent
import android.content.SharedPreferences
import android.webkit.CookieManager
import android.webkit.WebStorage
import androidx.core.content.edit
import androidx.room.Room
import androidx.security.crypto.EncryptedSharedPreferences
import androidx.security.crypto.MasterKey
import de.homecore.app.data.*
import de.homecore.app.push.HomeCorePushService
import java.io.File
import java.security.KeyStore
import java.util.UUID
import kotlinx.coroutines.*
import kotlinx.coroutines.flow.*
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.serialization.json.*

class HomeCore : Application() {
    private val pushIntent by lazy { Intent(this, HomeCorePushService::class.java) }
    private var stored: SharedPreferences? = null
    private val prefs get() = stored ?: openPreferences().also { stored = it }
    private fun openPreferences() =
        EncryptedSharedPreferences.create(this, "session",
            MasterKey.Builder(this).setKeyScheme(MasterKey.KeyScheme.AES256_GCM).build(),
            EncryptedSharedPreferences.PrefKeyEncryptionScheme.AES256_SIV,
            EncryptedSharedPreferences.PrefValueEncryptionScheme.AES256_GCM)

    val session = MutableStateFlow<Session?>(null)
    val pushEnabled = MutableStateFlow(false)

    override fun onCreate() {
        super.onCreate()
        runCatching {
            pushEnabled.value = prefs.getBoolean("push", true)
            prefs.getString("token", null)?.let { token ->
                session.value = Session(this, requireNotNull(prefs.getString("url", null)), token,
                    requireNotNull(prefs.getString("user", null)), requireNotNull(prefs.getString("key", null)))
            }
        }.onFailure {
            // A restored keyset may no longer be readable by this device's Keystore.
            session.value = null
            pushEnabled.value = false
            stored = null
            runCatching { deleteSharedPreferences("session") }
            runCatching {
                KeyStore.getInstance("AndroidKeyStore").apply { load(null) }
                    .deleteEntry(MasterKey.DEFAULT_MASTER_KEY_ALIAS)
            }
            runCatching { CookieManager.getInstance().removeAllCookies(null) }
        }
    }

    suspend fun login(url: String, username: String, password: String, device: String) {
        val origin = serverOrigin(url)
        saveSession(origin, HomeCoreApi(origin).login(username.trim(), password, device.trim()))
    }

    suspend fun pair(url: String, code: String, device: String) {
        val origin = serverOrigin(url)
        saveSession(origin, HomeCoreApi(origin).pair(requireNotNull(Pairing.normalize(code)), device.trim()))
    }

    private fun saveSession(origin: okhttp3.HttpUrl, result: JsonObject) {
        val token = requireNotNull(result.string("token")?.takeIf { it.matches(Regex("[A-Za-z0-9._~+/=-]+")) })
        val user = requireNotNull(result.obj("user")?.string("id"))
        val key = UUID.randomUUID().toString()
        prefs.edit {
            putBoolean("push", pushEnabled.value)
            putString("url", origin.toString())
            putString("token", token)
            putString("user", user)
            putString("key", key)
        }
        session.value = Session(this, origin.toString(), token, user, key)
    }

    fun setPush(enabled: Boolean) {
        prefs.edit { putBoolean("push", enabled) }
        pushEnabled.value = enabled
        if (!enabled) stopService(pushIntent)
    }

    fun logout() {
        val old = session.value ?: return
        session.value = null
        stopService(pushIntent)
        prefs.edit {
            clear()
            putBoolean("push", pushEnabled.value)
        }
        getSystemService(NotificationManager::class.java).cancelAll()
        CookieManager.getInstance().removeAllCookies(null)
        WebStorage.getInstance().deleteAllData()
        CoroutineScope(Dispatchers.IO).launch {
            old.close()
            runCatching { old.api.logout() }
        }
    }
}

class Session(private val app: HomeCore, url: String, token: String, val user: String, val key: String) {
    val api = HomeCoreApi(serverOrigin(url), token)
    val attachments = File(app.cacheDir, "attachments/$key")
    val cookie = "homecore_session=$token; Secure; HttpOnly; SameSite=Strict; Path=/"
    private val db = Room.databaseBuilder(app, HomeCoreDatabase::class.java, "mail-$key.db")
        .fallbackToDestructiveMigration(dropAllTables = true)
        .build()
    val dao = db.mail()
    val refresh = MutableStateFlow(0)
    val approvals = MutableStateFlow<List<Approval>>(emptyList())
    val expired = MutableStateFlow(false)
    val connected = MutableStateFlow(false)
    private val mailLock = Mutex()
    private val approvalLock = Mutex()

    suspend fun sync(account: String?, folder: MailFolder, term: String) = mailLock.withLock {
        val rows = api.messages(account, folder, term)
        dao.upsert(rows)
        rows.map { it.id }
    }

    suspend fun detail(id: String) = mailLock.withLock {
        val (message, body) = api.detail(id, dao.isDeleted(id) == true)
        dao.saveDetail(message, body)
        message
    }

    suspend fun patch(id: String, change: MailChange) = mailLock.withLock {
        api.patch(id, change)
        dao.flags(id, change.read, change.archived, change.starred, change.deleted)
        refresh.update { it + 1 }
    }

    suspend fun approvals() = approvalLock.withLock {
        approvals.value = api.approvals().filter { it.status == "pending" }
    }

    suspend fun resolve(id: String, approve: Boolean) = approvalLock.withLock {
        api.resolve(id, approve)
        approvals.value = approvals.value.filterNot { it.id == id }
        app.getSystemService(NotificationManager::class.java).cancel("approval/$id", 1)
    }

    suspend fun close() = mailLock.withLock {
        attachments.deleteRecursively()
        db.close()
        app.deleteDatabase("mail-$key.db")
    }
}
