package de.homecore.app.push

import android.app.*
import android.content.*
import android.net.Uri
import android.net.Network
import android.net.ConnectivityManager
import android.os.*
import android.widget.Toast
import androidx.core.app.NotificationCompat
import androidx.core.net.toUri
import de.homecore.app.*
import de.homecore.app.data.*
import kotlinx.coroutines.*
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.update
import kotlinx.serialization.json.jsonObject
import okhttp3.*

class HomeCorePushService : Service() {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    private val app get() = application as HomeCore
    private val manager get() = getSystemService(NotificationManager::class.java)
    private var running: Session? = null
    private var connection: Job? = null
    private val connectivity by lazy { getSystemService(ConnectivityManager::class.java) }
    private val network = MutableStateFlow<Network?>(null)
    private val callback = object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(current: Network) { network.value = current }
        override fun onLost(current: Network) { network.compareAndSet(current, null) }
    }
    private val recent = linkedMapOf<String, Push>()
    private val flags = PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT

    override fun onBind(intent: Intent?) = null

    override fun onCreate() {
        super.onCreate()
        manager.createNotificationChannels(listOf(
            NotificationChannel("connection", "Private connection", NotificationManager.IMPORTANCE_LOW),
            NotificationChannel("mail_normal", "Mail", NotificationManager.IMPORTANCE_DEFAULT),
            NotificationChannel("mail_high_2fa", "Priority mail and codes", NotificationManager.IMPORTANCE_HIGH),
            NotificationChannel("calendar", "Calendar", NotificationManager.IMPORTANCE_DEFAULT),
            NotificationChannel("session", "Session status", NotificationManager.IMPORTANCE_DEFAULT),
            NotificationChannel("approvals", "Approvals", NotificationManager.IMPORTANCE_HIGH),
        ))
        startForeground(100, status("Connecting to HomeCore"))
        network.value = connectivity.activeNetwork
        connectivity.registerDefaultNetworkCallback(callback)
    }

    private fun status(text: String) = NotificationCompat.Builder(this, "connection")
        .setSmallIcon(R.drawable.ic_homecore).setContentTitle(text).setOngoing(true)
        .setOnlyAlertOnce(true).setContentIntent(open(null)).build()

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        val session = app.session.value
        if (session == null || session.expired.value || !app.pushEnabled.value) {
            stopSelf()
            return START_NOT_STICKY
        }
        if (running !== session) {
            connection?.cancel()
            recent.clear()
            running = session
            connection = scope.launch {
                launch {
                    session.expired.first { it }
                    stopExpired(session)
                }
                network.collectLatest { current ->
                    if (current != null) connect(session)
                    else manager.notify(100, status("Waiting for network"))
                }
            }
        }
        if (intent?.getStringExtra("key") == session.key) scope.launch { act(session, intent) }
        return START_STICKY
    }

    // One coroutine owns the socket. All callbacks return to its main dispatcher before touching state.
    private suspend fun connect(session: Session) {
        var backoff = 1000L
        while (currentCoroutineContext().isActive && session === app.session.value) {
            val end = CompletableDeferred<Int>()
            val start = SystemClock.elapsedRealtime()
            val socket = session.api.socket(object : WebSocketListener() {
                override fun onOpen(webSocket: WebSocket, response: Response) {
                    scope.launch {
                        if (end.isCompleted || app.session.value !== session) return@launch
                        session.connected.value = true
                        session.refresh.update { it + 1 }
                        manager.notify(100, status("HomeCore connected"))
                    }
                }

                override fun onMessage(webSocket: WebSocket, text: String) {
                    if (text.length > 256_000) return
                    val frame = runCatching { wire.parseToJsonElement(text).jsonObject }.getOrNull() ?: return
                    val push = PushPayloadParser.parse(frame, session.user)
                    scope.launch {
                        if (end.isCompleted || app.session.value !== session) return@launch
                        val payload = frame.obj("data")?.obj("payload")
                        if (frame.string("event") in setOf("mail.enriched", "mail.suspicious_prompt") && payload != null) {
                            val id = payload.string("message_id")?.takeIf(::validId) ?: return@launch
                            attempt({}) { session.dao.saveExtraction(Extraction(id, payload.toString())) }
                            // A calendar proposal may follow an appointment extraction.
                            if (payload.obj("extracted")?.obj("appointment") != null) {
                                delay(1000)
                                session.refresh.update { it + 1 }
                            }
                            return@launch
                        }
                        if (frame.string("event") == "approvals.resolved") {
                            payload?.string("approval_id")?.let { manager.cancel("approval/$it", 1) }
                        }
                        session.refresh.update { it + 1 }
                        if (push == null) return@launch
                        // Core emits mail.received even for historical, read and rule-muted messages.
                        // Enrich the paired notify.push without bypassing the server's suppression policy.
                        if (frame.string("event") == "mail.received") {
                            recent[push.tag] = push
                            if (recent.size > 64) recent.remove(recent.keys.first())
                        } else {
                            val mail = recent.remove(push.tag)
                            post(session, push.copy(code = push.code ?: mail?.code, body = push.body.ifBlank { mail?.body.orEmpty() }))
                        }
                    }
                }

                override fun onClosing(webSocket: WebSocket, code: Int, reason: String) {
                    webSocket.close(1000, null)
                    end.complete(0)
                }
                override fun onClosed(webSocket: WebSocket, code: Int, reason: String) { end.complete(0) }
                override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
                    end.complete(response?.code ?: 0)
                }
            })
            val statusCode = try { end.await() } finally {
                end.cancel()
                socket.cancel()
                session.connected.value = false
            }
            if (statusCode == 401) {
                session.expired.value = true
                return
            }
            if (SystemClock.elapsedRealtime() - start > 60_000) backoff = 1000L
            manager.notify(100, status("Offline · reconnecting"))
            delay(backoff)
            backoff = (2 * backoff).coerceAtMost(60_000L)
        }
    }

    private fun stopExpired(session: Session) {
        if (app.session.value !== session) return
        connection?.cancel()
        if (manager.areNotificationsEnabled()) {
            manager.notify(101, NotificationCompat.Builder(this, "session")
                .setSmallIcon(R.drawable.ic_homecore)
                .setContentTitle("Session expired — Sign in again")
                .setAutoCancel(true).setContentIntent(open(null)).build())
        }
        stopForeground(STOP_FOREGROUND_REMOVE)
        stopSelf()
    }

    private fun open(link: String?) = PendingIntent.getActivity(this, 0,
        Intent(this, MainActivity::class.java).apply {
            action = Intent.ACTION_VIEW
            data = link?.let(Uri::parse)
            addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP)
        }, flags)

    private fun post(session: Session, push: Push) {
        if (!manager.areNotificationsEnabled()) return
        val builder = NotificationCompat.Builder(this, push.channel)
            .setSmallIcon(R.drawable.ic_homecore).setContentTitle(push.title)
            .setContentText(push.body).setSubText(push.account).setAutoCancel(true)
            .setVisibility(NotificationCompat.VISIBILITY_SECRET)
            .setStyle(NotificationCompat.BigTextStyle().bigText(push.body))
        fun button(label: String, verb: String, id: String) {
            val intent = Intent(this, HomeCorePushService::class.java).apply {
                action = verb
                data = "homecore-action://$verb/$id".toUri()
                putExtra("key", session.key)
                putExtra("tag", push.tag)
                if (verb == "copy") putExtra("code", push.code)
            }
            val pending = PendingIntent.getForegroundService(this, 0, intent, flags)
            builder.addAction(NotificationCompat.Action.Builder(0, label, pending)
                .setAuthenticationRequired(true).build())
        }
        when (val dest = push.destination) {
            is Destination.Calendar -> builder.setContentIntent(open("homecore://calendar/event/${dest.id}"))
            is Destination.Mail -> {
                builder.setContentIntent(open("homecore://mail/msg/${dest.id}"))
                if (push.code != null) button("Copy 2FA code", "copy", dest.id)
                button("Mark read", "read", dest.id)
                button("Archive", "archive", dest.id)
            }
            is Destination.Approvals -> {
                builder.setContentIntent(open("homecore://approvals" + (dest.id?.let { "/$it" } ?: "")))
                dest.id?.let {
                    button("Approve", "approve", it)
                    button("Reject", "reject", it)
                }
            }
        }
        manager.notify(push.tag, 1, builder.build())
    }

    private suspend fun act(session: Session, intent: Intent) {
        if (getSystemService(KeyguardManager::class.java).isDeviceLocked) return
        val id = intent.data?.lastPathSegment?.takeIf(::validId) ?: return
        try {
            when (intent.action) {
                "read" -> session.patch(id, read = true)
                "archive" -> session.patch(id, archive = true)
                "approve", "reject" -> session.resolve(id, intent.action == "approve")
                "copy" -> {
                    val clip = ClipData.newPlainText("HomeCore code", intent.getStringExtra("code") ?: return)
                    clip.description.extras = PersistableBundle().apply {
                        putBoolean("android.content.extra.IS_SENSITIVE", true)
                    }
                    getSystemService(ClipboardManager::class.java).setPrimaryClip(clip)
                    return
                }
                else -> return
            }
            manager.cancel(intent.getStringExtra("tag"), 1)
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            if (e is HttpFailure && e.status == 401) {
                session.expired.value = true
                return
            }
            Toast.makeText(this, "Action failed. Open HomeCore to retry.", Toast.LENGTH_LONG).show()
        }
    }

    override fun onDestroy() {
        connectivity.unregisterNetworkCallback(callback)
        scope.cancel()
        super.onDestroy()
    }
}
