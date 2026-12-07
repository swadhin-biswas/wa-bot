package dev.circewa.app

import android.Manifest
import android.annotation.SuppressLint
import android.content.Intent
import android.content.SharedPreferences
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.os.PowerManager
import android.provider.Settings
import android.view.View
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.LinearLayout
import android.widget.TextView
import android.widget.Toast
import androidx.appcompat.app.AppCompatActivity
import androidx.core.app.ActivityCompat
import androidx.core.content.ContextCompat
import com.google.android.material.button.MaterialButton
import com.google.android.material.textfield.TextInputEditText
import java.io.File
import java.io.RandomAccessFile
import java.util.UUID

class MainActivity : AppCompatActivity() {

    private lateinit var prefs: SharedPreferences
    private lateinit var webView: WebView
    private lateinit var pairLayout: LinearLayout
    private lateinit var txtPairing: TextView
    private lateinit var txtStatus: TextView
    private lateinit var txtLog: TextView
    private lateinit var editPhone: TextInputEditText
    private lateinit var uiToken: String
    private val handler = Handler(Looper.getMainLooper())
    private var webShown = false
    private var pageLoaded = false
    private var pageError = false

    private val uiRetry = object : Runnable {
        override fun run() {
            if (webShown && !pageLoaded) loadUi()
            handler.postDelayed(this, 2500)
        }
    }

    private val tick = object : Runnable {
        override fun run() {
            refreshPairing()
            handler.postDelayed(this, 1000)
        }
    }

    @SuppressLint("SetJavaScriptEnabled")
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_main)
        prefs = getSharedPreferences("settings", MODE_PRIVATE)
        uiToken = prefs.getString("ui_token", "").takeIf { !it.isNullOrEmpty() }
            ?: UUID.randomUUID().toString().also {
                prefs.edit().putString("ui_token", it).apply()
            }

        webView = findViewById(R.id.webView)
        pairLayout = findViewById(R.id.pairLayout)
        txtPairing = findViewById(R.id.txtPairing)
        txtStatus = findViewById(R.id.txtStatus)
        txtLog = findViewById(R.id.txtLog)
        editPhone = findViewById(R.id.editPhone)

        webView.settings.apply {
            javaScriptEnabled = true
            domStorageEnabled = true
            allowFileAccess = false
            allowContentAccess = false
            mixedContentMode = WebSettings.MIXED_CONTENT_NEVER_ALLOW
            mediaPlaybackRequiresUserGesture = false
        }
        webView.webViewClient = object : WebViewClient() {
            override fun onPageFinished(view: WebView?, url: String?) {
                if (!pageError) pageLoaded = true
            }

            override fun onReceivedError(
                view: WebView?, request: android.webkit.WebResourceRequest?,
                error: android.webkit.WebResourceError?
            ) {
                pageError = true
                pageLoaded = false
            }
        }
        webView.webChromeClient = object : android.webkit.WebChromeClient() {
            override fun onConsoleMessage(msg: android.webkit.ConsoleMessage?): Boolean {
                msg ?: return false
                android.util.Log.d("CIRCEWA-WEB", "${msg.lineNumber()}: ${msg.message()}")
                return true
            }
        }

        findViewById<MaterialButton>(R.id.btnPair).setOnClickListener {
            val phone = editPhone.text.toString().trim()
            if (phone.isEmpty()) {
                toast("Enter your phone number with country code")
            } else {
                txtPairing.text = ""
                startEngine(BotService.ACTION_PAIR, phone)
            }
        }
        findViewById<MaterialButton>(R.id.btnBattery).setOnClickListener { requestBatteryExemption() }

        if (!BotService.running) startEngine(BotService.ACTION_START, null)
        if (pairedMarker().exists()) showWeb() else handler.post(tick)

        if (Build.VERSION.SDK_INT >= 33 &&
            ContextCompat.checkSelfPermission(this, Manifest.permission.POST_NOTIFICATIONS) !=
            PackageManager.PERMISSION_GRANTED
        ) {
            ActivityCompat.requestPermissions(
                this, arrayOf(Manifest.permission.POST_NOTIFICATIONS), 1
            )
        }
    }

    private fun pairedMarker() = File(filesDir, "data/paired")

    private fun startEngine(action: String, phone: String?) {
        val intent = Intent(this, BotService::class.java).setAction(action)
        if (phone != null) intent.putExtra(BotService.EXTRA_PHONE, phone)
        ContextCompat.startForegroundService(this, intent)
    }

    private fun showWeb() {
        if (webShown) return
        webShown = true
        handler.removeCallbacks(tick)
        pairLayout.visibility = View.GONE
        webView.visibility = View.VISIBLE
        loadUi()
        handler.post(uiRetry)
    }

    private fun loadUi() {
        pageError = false
        pageLoaded = false
        webView.loadUrl("http://127.0.0.1:8765/?token=$uiToken")
    }

    private fun refreshPairing() {
        txtStatus.text = if (BotService.running) {
            getString(R.string.status_running)
        } else {
            getString(R.string.status_stopped)
        }
        val tail = tailFile(BotService.logFile ?: File(filesDir, "bot.log"))
        txtLog.text = tail.takeLast(12).joinToString("\n")
        tail.lastOrNull { it.contains("Pairing code:") }?.let {
            txtPairing.text = it.substringAfter("Pairing code:").trim()
        }
        if (pairedMarker().exists()) showWeb()
    }

    private fun tailFile(f: File, maxBytes: Int = 32 * 1024): List<String> {
        if (!f.exists()) return emptyList()
        return try {
            val len = f.length()
            val start = (len - maxBytes).coerceAtLeast(0)
            RandomAccessFile(f, "r").use { raf ->
                raf.seek(start)
                val bytes = ByteArray((len - start).toInt())
                raf.readFully(bytes)
                String(bytes, Charsets.UTF_8).split('\n')
            }
        } catch (_: Exception) {
            emptyList()
        }
    }

    private fun requestBatteryExemption() {
        val pm = getSystemService(PowerManager::class.java)
        if (pm.isIgnoringBatteryOptimizations(packageName)) {
            toast("Already exempt from battery optimization")
        } else {
            startActivity(
                Intent(
                    Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS,
                    Uri.parse("package:$packageName")
                )
            )
        }
    }

    private fun toast(msg: String) = Toast.makeText(this, msg, Toast.LENGTH_SHORT).show()

    override fun onBackPressed() {
        if (webShown && webView.canGoBack()) webView.goBack() else super.onBackPressed()
    }

    override fun onPause() {
        handler.removeCallbacks(tick)
        super.onPause()
    }

    override fun onResume() {
        super.onResume()
        if (!webShown) handler.post(tick)
    }

    override fun onDestroy() {
        handler.removeCallbacksAndMessages(null)
        webView.destroy()
        super.onDestroy()
    }
}
