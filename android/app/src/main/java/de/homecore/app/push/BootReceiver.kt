package de.homecore.app.push

import android.app.NotificationManager
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.util.Log
import de.homecore.app.HomeCore

class BootReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action != Intent.ACTION_BOOT_COMPLETED && intent.action != Intent.ACTION_MY_PACKAGE_REPLACED) return
        val app = context.applicationContext as HomeCore
        if (app.session.value == null || !app.pushEnabled.value ||
            !app.getSystemService(NotificationManager::class.java).areNotificationsEnabled()) return
        try {
            app.startForegroundService(Intent(app, HomeCorePushService::class.java))
        } catch (e: IllegalStateException) {
            // Background launches may be restricted. MainActivity retries on resume.
            Log.w("HomeCore", "Push start deferred until next launch", e)
        }
    }
}
