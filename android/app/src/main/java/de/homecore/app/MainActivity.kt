package de.homecore.app

import android.Manifest
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import android.os.Bundle
import android.widget.Toast
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.runtime.*
import androidx.lifecycle.compose.LifecycleResumeEffect
import de.homecore.app.push.*

class MainActivity : ComponentActivity() {
    private var destination by mutableStateOf<Destination?>(null)
    private val requestNotifications = registerForActivityResult(ActivityResultContracts.RequestPermission()) { allowed ->
        (application as HomeCore).setPush(allowed)
        if (!allowed) Toast.makeText(this,
            "Private push is off. Allow notifications in Android settings for mail and approval alerts.",
            Toast.LENGTH_LONG).show()
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        if (savedInstanceState == null) destination = DeepLinkParser.parse(intent.dataString)
        val app = application as HomeCore
        setContent {
            val session by app.session.collectAsState()
            val enabled by app.pushEnabled.collectAsState()
            LifecycleResumeEffect(session, enabled) {
                if (session?.expired?.value == false && enabled) {
                    if (Build.VERSION.SDK_INT >= 33 &&
                        checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
                        requestNotifications.launch(Manifest.permission.POST_NOTIFICATIONS)
                    } else {
                        startForegroundService(Intent(this@MainActivity, HomeCorePushService::class.java))
                    }
                }
                onPauseOrDispose {}
            }
            HomeCoreApp(app, session, destination) { destination = null }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        destination = DeepLinkParser.parse(intent.dataString)
    }
}
