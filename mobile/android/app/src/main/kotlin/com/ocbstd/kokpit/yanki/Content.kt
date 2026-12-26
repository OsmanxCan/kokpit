package com.ocbstd.kokpit.yanki

import java.io.ByteArrayOutputStream
import java.nio.BufferUnderflowException
import java.nio.ByteBuffer
import java.nio.charset.CharacterCodingException
import java.nio.charset.CodingErrorAction
import kotlin.math.roundToInt

class Member(val identity: PublicIdentity, val name: String)

/** What a packet says once it is opened. */
sealed class Content {
    class Text(val name: String, val body: String) : Content()

    /** "These direct messages reached me." */
    class Receipt(val ids: List<MessageId>) : Content()

    /** The key of a group and its members. Only ever sent encrypted to one person. */
    class Invite(val groupId: String, val key: ByteArray, val title: String, val members: List<Member>) : Content()

    /** "I added you." */
    class Hello(val name: String) : Content()

    /** The server passing on what [userId] wrote in the browser. Only valid with the server's signature. */
    class Relayed(val userId: String, val name: String, val body: String) : Content()

    /** How someone is doing in an emergency. */
    class Report(val status: Status) : Content()

    /** "Make a sound so that I can find you." Obeyed only by a phone that signals for help. */
    class Ring : Content()

    fun encode(): ByteArray {
        val out = ByteArrayOutputStream()
        when (this) {
            is Text -> {
                out.write(1)
                out.text8(name, MAX_NAME)
                out.text16(body)
            }
            is Receipt -> {
                require(ids.size in 1..MAX_RECEIPTS)
                out.write(2)
                out.write(ids.size)
                ids.forEach { out.write(it.bytes) }
            }
            is Invite -> {
                require(key.size == GROUP_KEY && members.size in 1..MAX_MEMBERS)
                out.write(3)
                out.write(groupId.fromHex())
                out.write(key)
                out.text8(title, MAX_NAME)
                out.write(members.size)
                for (m in members) {
                    out.write(m.identity.raw)
                    out.text8(m.name, MAX_NAME)
                }
            }
            is Hello -> {
                out.write(4)
                out.text8(name, MAX_NAME)
            }
            is Relayed -> {
                out.write(5)
                out.text8(userId, MAX_NAME)
                out.text8(name, MAX_NAME)
                out.text16(body)
            }
            is Report -> with(status) {
                out.write(6)
                out.write(condition.ordinal)
                out.write(battery ?: 255)
                out.write(people.coerceIn(0, 255))
                out.write(if (place == null) 0 else 1)
                if (place != null) {
                    out.write(
                        ByteBuffer.allocate(18).putInt((place.latitude * 1e6).roundToInt()).putInt((place.longitude * 1e6).roundToInt())
                            .putShort(place.accuracyM.coerceIn(0, 65535).toShort()).putLong(place.at).array(),
                    )
                }
                out.write(beacon.fromHex())
                out.text8(name, MAX_NAME)
                val raw = note.toByteArray()
                require(raw.size <= MAX_NOTE)
                out.write(raw.size)
                out.write(raw)
            }
            is Ring -> out.write(7)
        }
        return out.toByteArray()
    }

    companion object {
        const val MAX_NAME = 60
        const val MAX_BODY = 2000
        const val MAX_RECEIPTS = 50
        const val MAX_MEMBERS = 25
        const val GROUP_KEY = 32
        const val MAX_NOTE = 200

        /** Null for malformed content and for types added by newer versions. */
        fun decode(raw: ByteArray): Content? {
            val b = ByteBuffer.wrap(raw)
            return try {
                val content = when (b.get().toInt()) {
                    1 -> Text(b.text8() ?: return null, b.text16() ?: return null)
                    2 -> {
                        val n = b.get().toInt() and 0xff
                        if (n !in 1..MAX_RECEIPTS) return null
                        Receipt(List(n) { MessageId(b.take(MessageId.SIZE)) })
                    }
                    3 -> {
                        val group = b.take(16).toHex()
                        val key = b.take(GROUP_KEY)
                        val title = b.text8() ?: return null
                        val n = b.get().toInt() and 0xff
                        if (n !in 1..MAX_MEMBERS) return null
                        val members = List(n) {
                            Member(
                                PublicIdentity.parse(b.take(PublicIdentity.SIZE)) ?: return null,
                                b.text8() ?: return null,
                            )
                        }
                        Invite(group, key, title, members)
                    }
                    4 -> Hello(b.text8() ?: return null)
                    5 -> Relayed(b.text8() ?: return null, b.text8() ?: return null, b.text16() ?: return null)
                    6 -> Report(b.status() ?: return null)
                    7 -> Ring()
                    else -> return null
                }
                if (b.hasRemaining()) null else content
            } catch (_: BufferUnderflowException) {
                null
            }
        }

        /** Shown names must not break lines or hide characters. */
        fun validName(name: String) =
            name.isNotBlank() && name.toByteArray().size <= MAX_NAME && name.none { it.isISOControl() || it in '\u202a'..'\u202e' || it in '\u2066'..'\u2069' }

        private fun ByteArrayOutputStream.text8(text: String, max: Int) {
            val raw = text.toByteArray()
            require(raw.size in 1..max)
            write(raw.size)
            write(raw)
        }

        private fun ByteBuffer.status(): Status? {
            val condition = Condition.entries.getOrNull(get().toInt()) ?: return null
            val battery = get().toInt() and 0xff
            val people = get().toInt() and 0xff
            val place = when (get().toInt()) {
                0 -> null
                1 -> {
                    val lat = int / 1e6
                    val lon = int / 1e6
                    val accuracy = short.toInt() and 0xffff
                    if (lat !in -90.0..90.0 || lon !in -180.0..180.0) return null
                    Place(lat, lon, accuracy, long)
                }
                else -> return null
            }
            val beacon = take(8).toHex()
            val name = text8() ?: return null
            val size = get().toInt() and 0xff
            if (size > MAX_NOTE) return null
            val note = utf8(take(size)) ?: return null
            return Status(condition, battery.takeIf { it <= 100 }, people, place, beacon, name, note)
        }

        private fun ByteArrayOutputStream.text16(text: String) {
            val raw = text.toByteArray()
            require(raw.size in 1..MAX_BODY)
            write(raw.size shr 8)
            write(raw.size)
            write(raw)
        }

        private fun ByteBuffer.text16(): String? {
            val size = short.toInt() and 0xffff
            return if (size in 1..MAX_BODY) utf8(take(size)) else null
        }

        private fun ByteBuffer.take(n: Int): ByteArray {
            if (n > remaining()) throw BufferUnderflowException()
            return ByteArray(n).also { get(it) }
        }

        private fun ByteBuffer.text8(): String? =
            utf8(take(get().toInt() and 0xff))?.takeIf { validName(it) }

        private fun utf8(raw: ByteArray): String? = try {
            Charsets.UTF_8.newDecoder()
                .onMalformedInput(CodingErrorAction.REPORT)
                .onUnmappableCharacter(CodingErrorAction.REPORT)
                .decode(ByteBuffer.wrap(raw)).toString()
        } catch (_: CharacterCodingException) {
            null
        }
    }
}
