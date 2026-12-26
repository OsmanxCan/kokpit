package com.ocbstd.kokpit.yanki

import java.io.ByteArrayOutputStream
import java.nio.ByteBuffer

/** Frame types exchanged on a link. */
object Frame {
    /** Protocol version (1 byte) + link node id (8 bytes). */
    const val HELLO: Byte = 1

    /** Any number of 16-byte ids the sender already has. */
    const val HAVE: Byte = 2

    /** All HAVE frames were sent; the other side may now send what is missing. */
    const val HAVE_END: Byte = 3

    /** One encoded [Packet]. */
    const val MESSAGE: Byte = 4

    /** "I am shaking right now." Only for direct neighbours, never passed on. */
    const val SHAKE: Byte = 5

    const val MAX_PAYLOAD = 4096

    fun encode(type: Byte, payload: ByteArray = ByteArray(0)): ByteArray {
        require(payload.size <= MAX_PAYLOAD)
        return ByteBuffer.allocate(3 + payload.size)
            .put(type).putShort(payload.size.toShort()).put(payload).array()
    }
}

/**
 * Bluetooth delivers small chunks in order; this joins them back into frames.
 * Returns false when the stream is broken and the link must be dropped.
 */
class FrameReader(private val onFrame: (type: Byte, payload: ByteArray) -> Unit) {
    private val pending = ByteArrayOutputStream()

    fun feed(chunk: ByteArray): Boolean {
        pending.write(chunk)
        val data = pending.toByteArray()
        var pos = 0
        while (data.size - pos >= 3) {
            val len = ((data[pos + 1].toInt() and 0xff) shl 8) or (data[pos + 2].toInt() and 0xff)
            if (len > Frame.MAX_PAYLOAD) return false
            if (data.size - pos < 3 + len) break
            onFrame(data[pos], data.copyOfRange(pos + 3, pos + 3 + len))
            pos += 3 + len
        }
        pending.reset()
        pending.write(data, pos, data.size - pos)
        return true
    }
}

fun ByteArray.toHex(): String = joinToString("") { "%02x".format(it.toInt() and 0xff) }

fun String.fromHex(): ByteArray {
    require(length % 2 == 0)
    return ByteArray(length / 2) { substring(it * 2, it * 2 + 2).toInt(16).toByte() }
}

/** Outgoing bytes of one link, handed out in pieces no larger than the connection allows. */
class ChunkQueue {
    private val parts = ArrayDeque<ByteArray>()
    private var offset = 0

    val isEmpty get() = parts.isEmpty()

    fun add(bytes: ByteArray) {
        if (bytes.isNotEmpty()) parts.addLast(bytes)
    }

    /** Fills the piece from several frames when they are short. Null when there is nothing left. */
    fun next(size: Int): ByteArray? {
        if (parts.isEmpty()) return null
        val out = ByteArrayOutputStream(size)
        while (parts.isNotEmpty() && out.size() < size) {
            val head = parts.first()
            val n = minOf(size - out.size(), head.size - offset)
            out.write(head, offset, n)
            offset += n
            if (offset == head.size) {
                parts.removeFirst()
                offset = 0
            }
        }
        return out.toByteArray()
    }
}
