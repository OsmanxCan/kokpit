package com.ocbstd.kokpit.yanki

import java.io.File
import java.io.IOException
import java.io.OutputStream
import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.util.concurrent.Executors

/**
 * Offers one file to phones on our own Wi-Fi: a page that explains, and the file. Knows no other
 * paths and never reads anything from a request but its first line.
 */
class FileServer(private val file: File, private val name: String, private val page: String, address: InetAddress) {
    private val socket = ServerSocket(0, 20, address)
    private val pool = Executors.newFixedThreadPool(8)
    val url = "http://${address.hostAddress}:${socket.localPort}/"

    /** Downloads that reached the end. */
    @Volatile
    var finished = 0
        private set

    fun start() {
        Thread({
            while (true) {
                val client = try {
                    socket.accept()
                } catch (_: IOException) {
                    break // stopped
                }
                try {
                    pool.execute { answer(client) }
                } catch (_: RuntimeException) {
                    client.close()
                }
            }
        }, "yanki-files").start()
    }

    fun stop() {
        try {
            socket.close()
        } catch (_: IOException) {
            // closed already
        }
        pool.shutdownNow()
    }

    private fun answer(client: Socket) {
        try {
            client.use {
                it.soTimeout = 15_000
                val line = readLine(it) ?: return
                val (method, target) = line.split(' ').let { p -> if (p.size < 2) return else p[0] to p[1] }
                val out = it.getOutputStream()
                when {
                    method != "GET" && method != "HEAD" -> head(out, "405 Method Not Allowed", "text/plain", 0)
                    target == "/" -> {
                        val body = page.toByteArray()
                        head(out, "200 OK", "text/html; charset=utf-8", body.size.toLong())
                        if (method == "GET") out.write(body)
                    }
                    target == "/$name" -> {
                        head(out, "200 OK", TYPE, file.length(), "Content-Disposition: attachment; filename=\"$name\"\r\n")
                        if (method == "GET") {
                            file.inputStream().use { f -> f.copyTo(out, 64 * 1024) }
                            out.flush()
                            synchronized(this) { finished++ }
                        }
                    }
                    else -> head(out, "404 Not Found", "text/plain", 0)
                }
                out.flush()
                it.shutdownOutput()
                // Closing with unread input would reset the connection and cut the file off.
                val rest = ByteArray(1024)
                while (it.getInputStream().read(rest) > 0) Unit
            }
        } catch (_: IOException) {
            // the other phone left
        }
    }

    private fun head(out: OutputStream, status: String, type: String, length: Long, more: String = "") = out.write(
        ("HTTP/1.1 $status\r\nContent-Type: $type\r\nContent-Length: $length\r\nConnection: close\r\n$more\r\n").toByteArray(),
    )

    private fun readLine(client: Socket): String? {
        val input = client.getInputStream()
        val line = StringBuilder()
        while (line.length < 2000) {
            when (val c = input.read()) {
                -1 -> return null
                '\n'.code -> return line.toString().trim()
                else -> line.append(c.toChar())
            }
        }
        return null
    }

    companion object {
        const val TYPE = "application/vnd.android.package-archive"
    }
}
