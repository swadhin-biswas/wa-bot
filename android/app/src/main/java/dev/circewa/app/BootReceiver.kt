package dev.circewa.app

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import androidx.core.content.ContextCompat
import java.io.File

/** Restarts the engine after reboot when the user enabled it and the device is paired. */
class BootReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action != Intent.ACTION_BOOT_COMPLETED) return
        val prefs = context.getSharedPreferences("settings", Context.MODE_PRIVATE)
        if (!prefs.getBoolean("boot_start", true)) return
        if (!File(context.filesDir, "data/device.db").exists()) return
        ContextCompat.startForegroundService(
            context, Intent(context, BotService::class.java).setAction(BotService.ACTION_START)
        )
    }
}
