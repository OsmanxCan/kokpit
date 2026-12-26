package com.ocbstd.kokpit.yanki

import java.nio.ByteBuffer

/** 16-byte message identifier, usable as a map key. */
class MessageId(val bytes: ByteArray) {
    init {
        require(bytes.size == SIZE)
    }

    val hex: String get() = bytes.toHex()

    override fun equals(other: Any?) = other is MessageId && bytes.contentEquals(other.bytes)
    override fun hashCode() = bytes.contentHashCode()
    override fun toString() = hex

    companion object {
        const val SIZE = 16
    }
}

/**
 * What travels between phones. A phone that only forwards a packet sees the header and an opaque
 * payload, see [Sealer]. The format is documented in mobile/PROTOKOL.md and must stay identical on
 * every platform.
 */
class Packet(
    val id: MessageId,
    /** Sender's clock, milliseconds since the epoch. */
    val createdAt: Long,
    val kind: Byte,
    /** Higher goes first when a connection is short. */
    val priority: Byte,
    val payload: ByteArray,
    /** Number of phones that forwarded this copy. Informational and not authenticated. */
    val hops: Int = 0,
) {
    /** The part protected by encryption and signatures: everything except the hop count. */
    val header: ByteArray
        get() = ByteBuffer.allocate(HEADER - 1)
            .put(VERSION).put(id.bytes).putLong(createdAt).put(kind).put(priority).array()

    fun encode(): ByteArray {
        require(payload.size in 1..MAX_PAYLOAD)
        return ByteBuffer.allocate(HEADER + payload.size)
            .put(VERSION).put(hops.coerceIn(0, 255).toByte()).put(id.bytes).putLong(createdAt)
            .put(kind).put(priority).put(payload).array()
    }

    fun forwarded() = Packet(id, createdAt, kind, priority, payload, (hops + 1).coerceAtMost(255))

    companion object {
        const val VERSION: Byte = 1

        /** Readable by everyone nearby, signed. */
        const val OPEN: Byte = 0

        /** Encrypted for one person. */
        const val DIRECT: Byte = 1

        /** Encrypted with a group's key. */
        const val GROUP: Byte = 2

        const val CHAT: Byte = 0
        const val SAFE: Byte = 1
        const val HELP: Byte = 2

        private const val HEADER = 1 + 1 + MessageId.SIZE + 8 + 1 + 1
        const val MAX_PAYLOAD = Frame.MAX_PAYLOAD - HEADER

        /** Returns null for anything malformed; input comes from unknown phones. */
        fun decode(raw: ByteArray): Packet? {
            if (raw.size !in HEADER + 1..HEADER + MAX_PAYLOAD || raw[0] != VERSION) return null
            val b = ByteBuffer.wrap(raw)
            b.get()
            val hops = b.get().toInt() and 0xff
            val id = ByteArray(MessageId.SIZE).also { b.get(it) }
            val createdAt = b.long
            val kind = b.get()
            val priority = b.get()
            if (kind !in OPEN..GROUP || priority !in CHAT..HELP) return null
            return Packet(MessageId(id), createdAt, kind, priority, ByteArray(b.remaining()).also { b.get(it) }, hops)
        }
    }
}
