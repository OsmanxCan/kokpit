package com.ocbstd.kokpit

import android.annotation.SuppressLint
import android.content.ClipData
import android.content.ContentProvider
import android.content.ContentValues
import android.content.Context
import android.content.Intent
import android.database.Cursor
import android.database.MatrixCursor
import android.net.Uri
import android.net.wifi.WifiManager
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.os.ParcelFileDescriptor
import android.provider.OpenableColumns
import com.ocbstd.kokpit.yanki.FileServer
import java.io.File
import java.io.FileNotFoundException
import java.io.IOException
import java.net.Inet4Address
import java.net.InetAddress
import java.net.NetworkInterface

/** Hands this app itself to other phones, without internet. */
object ShareApp {
    const val FILE = "Kokpit.apk"

    /**
     * The installed app as one file. Null when the store delivered it in parts: a single part
     * can't be installed. Our own builds switch that off, see build.gradle.kts.
     */
    fun apk(context: Context): File? =
        context.applicationInfo.takeIf { it.splitSourceDirs.isNullOrEmpty() }?.let { File(it.sourceDir) }

    /** Android's own share sheet: Quick Share, Bluetooth, other apps. */
    fun intent(context: Context): Intent {
        val uri = Uri.parse("content://${context.packageName}.apk/$FILE")
        val send = Intent(Intent.ACTION_SEND).setType(FileServer.TYPE).putExtra(Intent.EXTRA_STREAM, uri)
            .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
        send.clipData = ClipData.newRawUri(FILE, uri) // carries the permission through the share sheet
        return Intent.createChooser(send, "Kokpit'i paylaş")
    }
}

/** Gives other apps read access to our APK, and to nothing else, when the user shares it. */
class ApkProvider : ContentProvider() {
    override fun onCreate() = true
    override fun getType(uri: Uri) = FileServer.TYPE

    override fun openFile(uri: Uri, mode: String): ParcelFileDescriptor {
        val file = context?.let(ShareApp::apk)
        if (mode != "r" || uri.path != "/${ShareApp.FILE}" || file == null) throw FileNotFoundException()
        return ParcelFileDescriptor.open(file, ParcelFileDescriptor.MODE_READ_ONLY)
    }

    override fun query(uri: Uri, projection: Array<out String>?, selection: String?, args: Array<out String>?, order: String?): Cursor {
        val columns = projection?.filter { it == OpenableColumns.DISPLAY_NAME || it == OpenableColumns.SIZE }
            ?: listOf(OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE)
        return MatrixCursor(columns.toTypedArray(), 1).apply {
            addRow(columns.map { if (it == OpenableColumns.SIZE) context?.let(ShareApp::apk)?.length() else ShareApp.FILE })
        }
    }

    override fun insert(uri: Uri, values: ContentValues?): Uri? = null
    override fun delete(uri: Uri, selection: String?, args: Array<out String>?) = 0
    override fun update(uri: Uri, values: ContentValues?, selection: String?, args: Array<out String>?) = 0
}

/**
 * Opens a Wi-Fi network of this phone, without internet, and offers the app there. The other phone
 * needs nothing but its camera and browser. Use it on the main thread.
 */
object Hotspot {
    class Offer(val ssid: String, val password: String, val url: String)

    private val main = Handler(Looper.getMainLooper())
    private var reservation: Any? = null // its class exists only from Android 8 on
    private var server: FileServer? = null
    private var starting = false

    /** Phones that have the whole file. */
    val finished get() = server?.finished ?: 0
    val open get() = reservation != null

    @SuppressLint("MissingPermission") // the caller asks for it
    fun start(context: Context, done: (Offer?, String?) -> Unit) {
        if (Build.VERSION.SDK_INT < 26) return done(null, "Bu yöntem Android 8 ve üstünde çalışır. Paylaş düğmesini kullan.")
        if (starting) return
        stop()
        val apk = ShareApp.apk(context) ?: return done(null, SPLIT)
        starting = true
        val before = addresses()
        val wifi = context.applicationContext.getSystemService(Context.WIFI_SERVICE) as WifiManager
        fun fail(text: String) {
            starting = false
            stop()
            done(null, text)
        }
        try {
            wifi.startLocalOnlyHotspot(
                object : WifiManager.LocalOnlyHotspotCallback() {
                    override fun onStarted(r: WifiManager.LocalOnlyHotspotReservation) {
                        reservation = r
                        val (ssid, password) = credentials(r) ?: return fail("Wi-Fi ağının adı alınamadı")
                        serve(apk, before, 20) { url ->
                            if (url == null) return@serve fail("Wi-Fi ağı açıldı ama adresi bulunamadı")
                            starting = false
                            main.postDelayed(::stop, MAX_MS)
                            done(Offer(ssid, password, url), null)
                        }
                    }

                    override fun onStopped() = stop()

                    override fun onFailed(reason: Int) = fail(
                        if (reason == ERROR_TETHERING_DISALLOWED) "Bu telefonda ağ açmaya izin yok"
                        else "Wi-Fi ağı açılamadı. Telefonun kendi erişim noktası (hotspot) açıksa kapatıp yeniden dene.",
                    )
                },
                main,
            )
        } catch (_: SecurityException) {
            fail("Konum veya yakındaki cihazlar izni gerekiyor; konum da açık olmalı")
        } catch (e: IllegalStateException) {
            fail("Wi-Fi ağı zaten açılıyor")
        }
    }

    fun stop() {
        main.removeCallbacksAndMessages(null)
        starting = false
        server?.stop()
        server = null
        if (Build.VERSION.SDK_INT >= 26) (reservation as? WifiManager.LocalOnlyHotspotReservation)?.close()
        reservation = null
    }

    /** The address appears a moment after the network. */
    private fun serve(apk: File, before: Set<InetAddress>, tries: Int, done: (String?) -> Unit) {
        val now = addresses()
        val address = (now - before).firstOrNull() ?: now.takeIf { tries == 0 }?.firstOrNull()
        when {
            address != null -> try {
                server = FileServer(apk, ShareApp.FILE, PAGE, address).also { it.start() }
                done(server?.url)
            } catch (_: IOException) {
                done(null)
            }
            tries == 0 -> done(null)
            else -> main.postDelayed({ serve(apk, before, tries - 1, done) }, 250)
        }
    }

    /** Private IPv4 addresses, without mobile data. */
    private fun addresses(): Set<InetAddress> = try {
        NetworkInterface.getNetworkInterfaces()?.toList().orEmpty()
            .filter { it.isUp && !it.isLoopback && !it.isPointToPoint && !it.name.startsWith("rmnet") && !it.name.startsWith("ccmni") }
            .flatMap { it.inetAddresses.toList() }.filter { it is Inet4Address && it.isSiteLocalAddress }.toSet()
    } catch (_: IOException) {
        emptySet()
    }

    @SuppressLint("NewApi") // only called from Android 8 on
    @Suppress("DEPRECATION")
    private fun credentials(r: WifiManager.LocalOnlyHotspotReservation): Pair<String, String>? {
        if (Build.VERSION.SDK_INT >= 30) {
            val c = r.softApConfiguration
            return (c.ssid ?: return null) to (c.passphrase ?: return null)
        }
        val c = r.wifiConfiguration ?: return null
        return (c.SSID ?: return null).trim('"') to (c.preSharedKey ?: return null).trim('"')
    }

    /** Text of the QR code that joins the network. */
    fun joinCode(offer: Offer): String {
        fun escape(text: String) = text.replace(Regex("([\\\\;,:\"])"), "\\\\$1")
        return "WIFI:T:WPA;S:${escape(offer.ssid)};P:${escape(offer.password)};;"
    }

    const val SPLIT = "Uygulama bu telefona parçalı kurulmuş, tek dosya olarak verilemez. " +
        "Karşıdaki telefon Google Play'den veya GitHub'dan kurabilir."
    private const val MAX_MS = 20 * 60_000L

    private val PAGE = """<!DOCTYPE html><html lang="tr"><meta charset="utf-8">
        <meta name="viewport" content="width=device-width,initial-scale=1"><title>Kokpit</title>
        <style>body{font:18px/1.5 sans-serif;max-width:32em;margin:auto;padding:24px;background:#111;color:#eee}
        a{display:block;background:#c0392b;color:#fff;text-align:center;padding:18px;border-radius:12px;text-decoration:none;font-size:20px}</style>
        <h1>Kokpit</h1><p>İnternet olmadan yakındaki telefonlarla mesajlaşma ve acil durum.</p>
        <p><a href="/${ShareApp.FILE}">İndir (Android)</a></p>
        <ol><li>İndirilen dosyayı aç.</li><li>Telefon "bilinmeyen uygulama" derse tarayıcıya bu seferlik izin ver.</li>
        <li>Kurulum bitince bu Wi-Fi ağından çık.</li></ol>
        <p>Dosyayı sadece yanındaki, tanıdığın birinden al.</p></html>"""
}
