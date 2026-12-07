package dev.circewa.app

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Intent
import android.content.pm.ServiceInfo
import android.os.IBinder
import android.os.PowerManager
import androidx.core.app.NotificationCompat
import androidx.core.app.ServiceCompat
import java.io.File

/**
 * Foreground service that owns the CIRCEWA engine process.
 * The engine is the Go companion client shipped as libcircewa.so in jniLibs;
 * it is executed from nativeLibraryDir (the only executable location allowed
 * to apps on modern Android) and writes everything under filesDir/data.
 */
class BotService : Service() {

    companion object {
        const val ACTION_START = "dev.circewa.app.START"
        const val ACTION_STOP = "dev.circewa.app.STOP"
        const val ACTION_PAIR = "dev.circewa.app.PAIR"
        const val EXTRA_PHONE = "phone"

        private const val CHANNEL_ID = "bot"
        private const val NOTIF_ID = 42
        private const val MAX_LOG_BYTES = 5L * 1024 * 1024

        @Volatile
        var running: Boolean = false
            private set

        @Volatile
        var logFile: File? = null
            private set
    }

    private var process: Process? = null
    private var wakeLock: PowerManager.WakeLock? = null

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onCreate() {
        super.onCreate()
        createChannel()
        val pm = getSystemService(PowerManager::class.java)
        wakeLock = pm.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "circewa:engine").apply {
            setReferenceCounted(false)
        }
        logFile = File(filesDir, "bot.log")
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        when (intent?.action) {
            ACTION_STOP -> {
                stopBot()
                stopSelf()
                return START_NOT_STICKY
            }
            ACTION_PAIR -> {
                stopBot()
                startBot(intent.getStringExtra(EXTRA_PHONE))
            }
            else -> startBot(null)
        }
        return START_STICKY
    }

    private fun startBot(phone: String?) {
        if (process?.isAlive == true) {
            appendLog("engine already running")
            return
        }
        val bin = File(applicationInfo.nativeLibraryDir, "libcircewa.so")
        if (!bin.exists()) {
            appendLog("engine binary missing: ${bin.absolutePath}")
            return
        }
        val dataDir = File(filesDir, "data").apply { mkdirs() }
        val prefs = getSharedPreferences("settings", MODE_PRIVATE)
        val uiToken = prefs.getString("ui_token", "").takeIf { !it.isNullOrEmpty() }
            ?: java.util.UUID.randomUUID().toString().also {
                prefs.edit().putString("ui_token", it).apply()
            }
        val cmd = mutableListOf(
            bin.absolutePath,
            "-data-dir", dataDir.absolutePath,
            "-dns", "8.8.8.8:53,1.1.1.1:53",
            "-serve", "127.0.0.1:8765",
            "-serve-token", uiToken
        )
        if (!phone.isNullOrBlank()) {
            cmd += "-phone"
            cmd += phone
        }
        val pb = ProcessBuilder(cmd)
            .directory(filesDir)
            .redirectErrorStream(true)
        pb.environment().apply {
            put("TELEGRAM_BOT_TOKEN", prefs.getString("tg_token", "").orEmpty())
            put("TELEGRAM_CHAT_ID", prefs.getString("tg_chat", "").orEmpty())
            put("TELEGRAM_MODE", prefs.getString("tg_mode", "off").orEmpty())
        }

        ServiceCompat.startForeground(
            this, NOTIF_ID, buildNotification("Starting engine…"),
            ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC
        )
        wakeLock?.acquire(6 * 60 * 60 * 1000L)

        try {
            val p = pb.start()
            process = p
            running = true
            appendLog("== engine started ==")
            Thread {
                try {
                    p.inputStream.bufferedReader().forEachLine { appendLog(it) }
                } catch (e: Exception) {
                    appendLog("log reader: ${e.message}")
                } finally {
                    running = false
                    updateNotification("Engine stopped")
                    wakeLock?.release()
                }
            }.start()
            updateNotification("Archiver running")
        } catch (e: Exception) {
            appendLog("start failed: ${e.message}")
            updateNotification("Start failed")
        }
    }

    private fun stopBot() {
        process?.let {
            if (it.isAlive) {
                it.destroy()
                appendLog("== engine stopped ==")
            }
        }
        process = null
        running = false
        wakeLock?.let { if (it.isHeld) it.release() }
        ServiceCompat.stopForeground(this, ServiceCompat.STOP_FOREGROUND_REMOVE)
    }

    @Synchronized
    private fun appendLog(line: String) {
        val f = logFile ?: return
        try {
            if (f.exists() && f.length() > MAX_LOG_BYTES) {
                f.writeText("")
            }
            f.appendText(line + "\n")
        } catch (_: Exception) {
        }
    }

    private fun createChannel() {
        val mgr = getSystemService(NotificationManager::class.java)
        val channel = NotificationChannel(
            CHANNEL_ID, "CIRCEWA engine", NotificationManager.IMPORTANCE_LOW
        )
        mgr.createNotificationChannel(channel)
    }

    private fun buildNotification(text: String): Notification {
        val open = PendingIntent.getActivity(
            this, 0, Intent(this, MainActivity::class.java),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT
        )
        val stop = PendingIntent.getService(
            this, 1, Intent(this, BotService::class.java).setAction(ACTION_STOP),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT
        )
        return NotificationCompat.Builder(this, CHANNEL_ID)
            .setContentTitle("CIRCEWA")
            .setContentText(text)
            .setSmallIcon(R.drawable.ic_stat)
            .setOngoing(true)
            .setContentIntent(open)
            .addAction(0, "Stop", stop)
            .build()
    }

    private fun updateNotification(text: String) {
        getSystemService(NotificationManager::class.java).notify(NOTIF_ID, buildNotification(text))
    }

    override fun onDestroy() {
        stopBot()
        super.onDestroy()
    }
}
