package com.ocbstd.kokpit.yanki

import android.content.Context
import android.net.ConnectivityManager
import android.net.Network
import android.os.Build
import java.io.IOException
import java.util.concurrent.Semaphore
import java.util.concurrent.TimeUnit

/**
 * Keeps the phone and its Kokpit server in step whenever there is internet: brings packets from
 * Bluetooth to the server, ours and other people's, and carries the server's messages back.
 */
class ServerLink(private val context: Context, private val yanki: Yanki, private val account: Account) {
    private val api = ServerApi(account.url, account.token)
    private val wake = Semaphore(0)

    @Volatile
    private var stopped = false

    @Volatile
    private var waiting = false

    /** Null while everything is fine; otherwise what the user should know. */
    @Volatile
    var problem: String? = "Bağlanılıyor"
        private set

    private val network = object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(network: Network) = kick()
    }

    fun start() {
        val manager = context.getSystemService(Context.CONNECTIVITY_SERVICE) as ConnectivityManager
        if (Build.VERSION.SDK_INT >= 24) manager.registerDefaultNetworkCallback(network)
        Thread(::run, "yanki-server").start()
    }

    fun stop() {
        stopped = true
        (context.getSystemService(Context.CONNECTIVITY_SERVICE) as ConnectivityManager).unregisterNetworkCallback(network)
        kick()
    }

    /** Something should be sent, or the internet came back. */
    fun kick() {
        wake.release()
        if (waiting) api.interrupt()
    }

    private fun report(text: String?) {
        if (problem == text) return
        problem = text
        yanki.log("sunucu: ${text ?: "bağlı"}")
        yanki.changed(Yanki.STATUS)
    }

    private fun run() {
        var failures = 0
        while (!stopped) {
            // Without the service or a screen nobody needs the server; save the battery.
            if (!yanki.active) {
                pause(60_000)
                continue
            }
            wake.drainPermits()
            try {
                val packets = yanki.onMesh { yanki.db.toUpload(BATCH) }
                val state = yanki.syncState
                waiting = packets.isEmpty()
                // A kick between reading the packets and here must not wait for the long request.
                val hurry = packets.isNotEmpty() || wake.availablePermits() > 0
                val result = try {
                    api.sync(state, packets.map { it.encode() }, if (hurry) 0 else WAIT_S, yanki.quakesHash)
                } finally {
                    waiting = false
                }
                // The account may have been changed while we were waiting.
                yanki.onMesh { if (!stopped) yanki.apply(result, first = state.cursor == 0L) }
                if (stopped) return
                failures = 0
                report(null)
                // Not accepted now (for example the database is down): don't ask again at once.
                if (packets.isNotEmpty() && result.accepted.isEmpty()) pause(30_000)
            } catch (e: ServerException) {
                if (e.code == 401) {
                    report("Bağlantı düştü. Şifren değişmiş veya telefon kaldırılmış olabilir; yeniden bağlan.")
                    pause(10 * 60_000L)
                } else {
                    report(e.message)
                    pause(backoff(++failures))
                }
            } catch (_: IOException) {
                if (wake.availablePermits() > 0 && !stopped) continue // interrupted by kick()
                report("Sunucuya ulaşılamıyor; mesajlar bağlantı gelince eşitlenecek")
                pause(backoff(++failures))
            }
        }
    }

    private fun backoff(failures: Int) = (5_000L shl (failures - 1).coerceAtMost(5))

    private fun pause(ms: Long) {
        wake.tryAcquire(ms, TimeUnit.MILLISECONDS)
    }

    private companion object {
        const val BATCH = 100

        /** Below the usual 60-second limit of proxies such as Cloudflare Tunnel and Nginx. */
        const val WAIT_S = 45
    }
}
