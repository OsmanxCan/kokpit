package com.ocbstd.kokpit

import android.annotation.SuppressLint
import android.app.Activity
import android.app.DownloadManager
import android.content.ActivityNotFoundException
import android.content.ContentValues
import android.content.Context
import android.content.Intent
import android.graphics.Bitmap
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.Environment
import android.os.SystemClock
import android.provider.MediaStore
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.view.WindowInsets
import android.webkit.CookieManager
import android.webkit.JavascriptInterface
import android.webkit.RenderProcessGoneDetail
import android.webkit.URLUtil
import android.webkit.ValueCallback
import android.webkit.WebChromeClient
import android.webkit.WebResourceError
import android.webkit.WebResourceRequest
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.Button
import android.widget.FrameLayout
import android.widget.LinearLayout
import android.widget.ProgressBar
import android.widget.TextView
import android.widget.Toast
import com.ocbstd.kokpit.yanki.Base64
import com.ocbstd.kokpit.yanki.ServerApi
import com.ocbstd.kokpit.yanki.Yanki
import java.io.File
import java.io.IOException

/**
 * One screen of the Kokpit panel (notes, files, settings…) inside the app. The registered phone
 * gets a fresh session for every screen, so nobody has to sign in again.
 */
class PanelActivity : Activity() {
    private lateinit var web: WebView
    private lateinit var progress: ProgressBar
    private lateinit var problem: LinearLayout
    private lateinit var problemText: TextView
    private lateinit var root: FrameLayout
    private lateinit var origin: Uri
    private var admin = false
    private var chosen: ValueCallback<Array<Uri>>? = null
    private var fullScreen: View? = null
    private var fullScreenDone: WebChromeClient.CustomViewCallback? = null
    private var leftAt = 0L
    private var lastRenewal = 0L
    private var renewing = false

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val account = Yanki.get(this).account
        val path = intent.getStringExtra(PATH) ?: "/"
        admin = intent.getBooleanExtra(ADMIN, false)
        // After Android killed the app the unlocking is forgotten too.
        if (account == null || !path.startsWith("/") || path.startsWith("//") || admin && !AdminLock.open) return finish()
        origin = Uri.parse(account.url)
        try {
            build()
        } catch (e: RuntimeException) { // no WebView on this phone, or it is being updated
            Toast.makeText(this, "Android System WebView kullanılamıyor: ${e.message}", Toast.LENGTH_LONG).show()
            return finish()
        }
        if (Build.VERSION.SDK_INT >= 33) onBackInvokedDispatcher.registerOnBackInvokedCallback(0) { back() }
        open(account.url + path)
    }

    @SuppressLint("SetJavaScriptEnabled", "AddJavascriptInterface") // only our own server is ever loaded
    private fun build() {
        web = WebView(this)
        web.settings.apply {
            javaScriptEnabled = true
            domStorageEnabled = true
            allowFileAccess = false
            allowContentAccess = false
            setGeolocationEnabled(false)
            mediaPlaybackRequiresUserGesture = false
        }
        CookieManager.getInstance().setAcceptThirdPartyCookies(web, false)
        web.webViewClient = Client()
        web.webChromeClient = Chrome()
        web.addJavascriptInterface(Bridge(), "KokpitApp")
        web.setDownloadListener { url, agent, disposition, type, _ -> download(url, agent, disposition, type) }
        web.visibility = View.INVISIBLE

        progress = ProgressBar(this)
        problemText = TextView(this).apply {
            gravity = Gravity.CENTER
            textSize = 16f
        }
        problem = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER
            setPadding(64, 64, 64, 64)
            visibility = View.GONE
            addView(problemText)
            addView(
                Button(this@PanelActivity).apply {
                    text = "Yeniden dene"
                    setOnClickListener { open(web.url ?: (origin.toString() + (intent.getStringExtra(PATH) ?: "/"))) }
                },
                LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT).apply { topMargin = 32 },
            )
        }
        root = FrameLayout(this)
        val all = ViewGroup.LayoutParams.MATCH_PARENT
        val own = ViewGroup.LayoutParams.WRAP_CONTENT
        root.addView(web, FrameLayout.LayoutParams(all, all))
        root.addView(problem, FrameLayout.LayoutParams(all, all))
        root.addView(progress, FrameLayout.LayoutParams(own, own, Gravity.CENTER))
        if (Build.VERSION.SDK_INT >= 30) {
            // From Android 15 on, apps draw behind the system bars and the keyboard.
            root.setOnApplyWindowInsetsListener { v, insets ->
                val i = insets.getInsets(WindowInsets.Type.systemBars() or WindowInsets.Type.displayCutout() or WindowInsets.Type.ime())
                v.setPadding(i.left, i.top, i.right, i.bottom)
                WindowInsets.CONSUMED
            }
        }
        setContentView(root)
    }

    /** Gets a new session and then loads [url]. */
    private fun open(url: String) {
        if (renewing) return
        val account = Yanki.get(this).account ?: return finish()
        renewing = true
        lastRenewal = SystemClock.elapsedRealtime()
        progress.visibility = View.VISIBLE
        problem.visibility = View.GONE
        Thread {
            val (cookie, error) = try {
                ServerApi(account.url, account.token).panelSession(admin) to null
            } catch (e: IOException) {
                null to (e.message ?: "bilinmeyen hata")
            }
            runOnUiThread {
                renewing = false
                if (isDestroyed) return@runOnUiThread
                if (cookie == null) return@runOnUiThread fail("Sunucuya ulaşılamadı.\n$error")
                CookieManager.getInstance().setCookie(account.url, cookie) { if (!isDestroyed) web.loadUrl(url) }
            }
        }.start()
    }

    private fun fail(text: String) {
        progress.visibility = View.GONE
        web.visibility = View.INVISIBLE
        problemText.text = text
        problem.visibility = View.VISIBLE
    }

    private fun ours(url: Uri) = url.scheme == origin.scheme && url.host == origin.host && url.port == origin.port

    override fun onStart() {
        super.onStart()
        Yanki.get(this).let {
            it.screen(true)
            it.panelChat = intent.getStringExtra(PATH)?.startsWith("/sohbet") == true
        }
        if (admin && leftAt != 0L && SystemClock.elapsedRealtime() - leftAt > AdminLock.KEEP_MS) finish()
        AdminLock.touch()
    }

    override fun onStop() {
        leftAt = SystemClock.elapsedRealtime()
        AdminLock.touch()
        Yanki.get(this).let {
            it.screen(false)
            it.panelChat = false
        }
        super.onStop()
    }

    override fun onResume() {
        super.onResume()
        if (::web.isInitialized) web.onResume()
    }

    override fun onPause() {
        if (::web.isInitialized) web.onPause()
        super.onPause()
    }

    override fun onDestroy() {
        if (::web.isInitialized) {
            root.removeView(web)
            web.destroy()
        }
        super.onDestroy()
    }

    @Deprecated("Deprecated in Java")
    override fun onBackPressed() = back()

    private fun back() {
        when {
            fullScreen != null -> fullScreenDone?.onCustomViewHidden()
            ::web.isInitialized && web.canGoBack() -> web.goBack()
            else -> finish()
        }
    }

    // ---- the page --------------------------------------------------------------------------

    private inner class Client : WebViewClient() {
        override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean {
            val url = request.url
            if (!ours(url)) {
                // Never load anything else here: it would see our bridge.
                if (url.scheme == "https" || url.scheme == "http" || url.scheme == "mailto" || url.scheme == "tel") outside(url)
                return true
            }
            // Files opened "in a new tab"; a WebView can't show a PDF.
            if (url.path?.startsWith("/api/") == true) {
                download(url.toString(), web.settings.userAgentString, null, null)
                return true
            }
            return false
        }

        override fun onPageStarted(view: WebView, url: String, favicon: Bitmap?) {
            problem.visibility = View.GONE
        }

        override fun onPageFinished(view: WebView, url: String) {
            if (problem.visibility == View.VISIBLE) return
            progress.visibility = View.GONE
            web.visibility = View.VISIBLE
        }

        override fun onReceivedError(view: WebView, request: WebResourceRequest, error: WebResourceError) {
            if (request.isForMainFrame) fail("Sayfa açılamadı.\n${error.description}")
        }

        override fun onRenderProcessGone(view: WebView, detail: RenderProcessGoneDetail): Boolean {
            finish() // otherwise the whole app, with the mesh, would be killed
            return true
        }
    }

    private inner class Chrome : WebChromeClient() {
        override fun onShowFileChooser(view: WebView, callback: ValueCallback<Array<Uri>>, params: FileChooserParams): Boolean {
            chosen?.onReceiveValue(null)
            chosen = callback
            val intent = params.createIntent()
            if (params.mode == FileChooserParams.MODE_OPEN_MULTIPLE) intent.putExtra(Intent.EXTRA_ALLOW_MULTIPLE, true)
            return try {
                @Suppress("DEPRECATION") // the replacement needs androidx
                startActivityForResult(intent, REQUEST_FILES)
                true
            } catch (_: ActivityNotFoundException) {
                chosen = null
                false
            }
        }

        override fun onShowCustomView(view: View, callback: CustomViewCallback) {
            if (fullScreen != null) return callback.onCustomViewHidden()
            fullScreen = view
            fullScreenDone = callback
            root.addView(view, FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT))
            bars(false)
        }

        override fun onHideCustomView() {
            root.removeView(fullScreen ?: return)
            fullScreen = null
            fullScreenDone = null
            bars(true)
        }
    }

    private fun bars(shown: Boolean) {
        if (Build.VERSION.SDK_INT >= 30) {
            window.insetsController?.let { if (shown) it.show(WindowInsets.Type.systemBars()) else it.hide(WindowInsets.Type.systemBars()) }
        } else {
            @Suppress("DEPRECATION")
            window.decorView.systemUiVisibility = if (shown) 0 else
                View.SYSTEM_UI_FLAG_FULLSCREEN or View.SYSTEM_UI_FLAG_HIDE_NAVIGATION or View.SYSTEM_UI_FLAG_IMMERSIVE_STICKY
        }
    }

    @Deprecated("Deprecated in Java")
    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
        @Suppress("DEPRECATION")
        super.onActivityResult(requestCode, resultCode, data)
        if (requestCode != REQUEST_FILES) return
        val clip = data?.clipData
        val files = when {
            resultCode != RESULT_OK -> null
            clip != null -> Array(clip.itemCount) { clip.getItemAt(it).uri }
            else -> data?.data?.let { arrayOf(it) }
        }
        chosen?.onReceiveValue(files)
        chosen = null
    }

    private fun outside(url: Uri) {
        try {
            startActivity(Intent(Intent.ACTION_VIEW, url).addCategory(Intent.CATEGORY_BROWSABLE))
        } catch (_: ActivityNotFoundException) {
            say("Bu bağlantıyı açacak uygulama yok")
        }
    }

    private fun say(text: String) = Toast.makeText(this, text, Toast.LENGTH_SHORT).show()

    // ---- files -----------------------------------------------------------------------------

    private fun download(url: String, agent: String?, disposition: String?, type: String?) {
        val uri = Uri.parse(url)
        if (!ours(uri)) return // blob: files arrive through the bridge
        val name = URLUtil.guessFileName(url, disposition, type)
        val request = DownloadManager.Request(uri)
            .addRequestHeader("Cookie", CookieManager.getInstance().getCookie(url).orEmpty())
            .addRequestHeader("User-Agent", agent ?: "KokpitMobil")
            .setTitle(name)
            .setNotificationVisibility(DownloadManager.Request.VISIBILITY_VISIBLE_NOTIFY_COMPLETED)
        if (type != null) request.setMimeType(type)
        // Before Android 10 the shared folder needs a permission; the app's own folder doesn't.
        if (Build.VERSION.SDK_INT >= 29) {
            request.setDestinationInExternalPublicDir(Environment.DIRECTORY_DOWNLOADS, name)
        } else {
            request.setDestinationInExternalFilesDir(this, Environment.DIRECTORY_DOWNLOADS, name)
        }
        try {
            (getSystemService(Context.DOWNLOAD_SERVICE) as DownloadManager).enqueue(request)
            say("İndiriliyor: $name")
        } catch (e: RuntimeException) {
            say("İndirilemedi: ${e.message}")
        }
    }

    /** What the panel can ask of the app, see web/src/lib/app.ts. Called on a background thread. */
    private inner class Bridge {
        @JavascriptInterface
        fun close() = runOnUiThread { finish() }

        @JavascriptInterface
        fun expired() = runOnUiThread {
            if (renewing) return@runOnUiThread
            if (SystemClock.elapsedRealtime() - lastRenewal < 10_000) {
                fail("Oturum açılamadı. Şifren değişmiş veya telefonun bağlantısı kaldırılmış olabilir.")
            } else {
                open(web.url ?: origin.toString())
            }
        }

        @JavascriptInterface
        fun save(name: String, type: String, base64: String) {
            val clean = name.replace(Regex("[\\\\/:*?\"<>|\\p{Cntrl}]"), "_").take(120).ifBlank { "dosya" }
            val error = try {
                write(clean, type, Base64.decode(base64) ?: throw IOException("dosya bozuk"))
                null
            } catch (e: IOException) {
                e.message
            }
            runOnUiThread { say(if (error == null) "İndirilenler'e kaydedildi: $clean" else "Kaydedilemedi: $error") }
        }
    }

    private fun write(name: String, type: String, data: ByteArray) {
        if (Build.VERSION.SDK_INT < 29) {
            File(getExternalFilesDir(Environment.DIRECTORY_DOWNLOADS) ?: throw IOException("depolama yok"), name).writeBytes(data)
            return
        }
        val values = ContentValues().apply {
            put(MediaStore.Downloads.DISPLAY_NAME, name)
            put(MediaStore.Downloads.MIME_TYPE, type.substringBefore(';'))
        }
        val uri = contentResolver.insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, values) ?: throw IOException("klasör açılamadı")
        (contentResolver.openOutputStream(uri) ?: throw IOException("dosya açılamadı")).use { it.write(data) }
    }

    companion object {
        private const val PATH = "path"
        private const val ADMIN = "admin"
        private const val REQUEST_FILES = 1

        fun intent(context: Context, path: String, admin: Boolean): Intent =
            Intent(context, PanelActivity::class.java).putExtra(PATH, path).putExtra(ADMIN, admin)
    }
}

/** Server screens ask for the phone's own lock again after a while. */
object AdminLock {
    const val KEEP_MS = 5 * 60_000L

    @Volatile
    private var until = 0L

    val open get() = SystemClock.elapsedRealtime() < until

    fun unlock() {
        until = SystemClock.elapsedRealtime() + KEEP_MS
    }

    /** Still in use. */
    fun touch() {
        if (open) unlock()
    }

    fun lock() {
        until = 0
    }
}
