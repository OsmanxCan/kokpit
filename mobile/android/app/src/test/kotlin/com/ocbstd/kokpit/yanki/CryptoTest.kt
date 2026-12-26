package com.ocbstd.kokpit.yanki

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File

class CryptoTest {
    private val a = Identity.import(Vectors.A.fromHex())
    private val b = Identity.import(Vectors.B.fromHex())
    private val id = MessageId(ByteArray(16) { it.toByte() })
    private val hello = Content.Text("Can", "merhaba").encode()

    private fun check(opened: Opened?) {
        assertEquals(a.public.id, opened!!.sender.id)
        val text = Content.decode(opened.content) as Content.Text
        assertEquals(Vectors.NAME, text.name)
        assertEquals(Vectors.BODY, text.body)
    }

    @Test
    fun `opens packets made by an independent implementation`() {
        check(Sealer.openOpen(Packet.decode(Vectors.OPEN.fromHex())!!))
        check(Sealer.openDirect(b, Packet.decode(Vectors.DIRECT.fromHex())!!))
        check(Sealer.openGroup(Vectors.GROUP_ID, Vectors.GROUP_KEY.fromHex(), Packet.decode(Vectors.GROUP.fromHex())!!))
        assertEquals(Vectors.SAFETY_CODE, PublicIdentity.safetyCode(a.public, b.public))
        assertEquals(Vectors.SAFETY_CODE, PublicIdentity.safetyCode(b.public, a.public))
    }

    @Test
    fun `only the addressee can read a direct message`() {
        val packet = Sealer.direct(a, b.public, id, 5, 0, hello)
        System.getenv("YANKI_OUT")?.let { File(it).writeText(packet.encode().toHex()) }
        assertNotNull(Sealer.openDirect(b, packet))
        assertNull(Sealer.openDirect(a, packet))
        assertNull(Sealer.openDirect(Identity.create(), packet))
        val hex = packet.encode().toHex()
        for (secret in listOf("merhaba".toByteArray(), "Can".toByteArray(), a.public.sign, b.public.agree, b.public.id.fromHex())) {
            assertTrue(secret.toHex() !in hex)
        }
    }

    @Test
    fun `any changed byte is noticed except the hop count`() {
        val key = ByteArray(32) { 1 }
        val group = "07".repeat(16)
        for (packet in listOf(
            Sealer.open(a, id, 5, 0, hello), Sealer.direct(a, b.public, id, 5, 0, hello), Sealer.group(a, group, key, id, 5, 0, hello),
        )) {
            val raw = packet.encode()
            fun opens(bytes: ByteArray) = Packet.decode(bytes)?.let {
                Sealer.openOpen(it) ?: Sealer.openDirect(b, it) ?: Sealer.openGroup(group, key, it)
            }
            assertNotNull(opens(raw.copyOf().also { it[1] = 9 }))
            for (i in raw.indices) {
                if (i != 1) assertNull("byte $i", opens(raw.copyOf().also { it[i] = (it[i].toInt() xor 1).toByte() }))
            }
        }
    }

    @Test
    fun `a message can't be moved to another person or group`() {
        // b opens a's message and seals the very same signed text for c
        val c = Identity.create()
        val packet = Sealer.direct(a, b.public, id, 5, 0, hello)
        val eph = packet.payload.copyOf(33)
        val key = Crypto.hkdf(b.agree(eph)!!, id.bytes, "yanki1 direct".toByteArray() + eph + b.public.agree)
        val signed = Crypto.decrypt(key, packet.header, packet.payload.copyOfRange(33, packet.payload.size))!!
        val e = Crypto.generate()
        val forC = Crypto.hkdf(
            Crypto.agree(e.privateKey, Crypto.publicKey(c.public.agree)!!), id.bytes,
            "yanki1 direct".toByteArray() + e.publicRaw + c.public.agree,
        )
        val moved = Packet(id, 5, Packet.DIRECT, 0, e.publicRaw + Crypto.encrypt(forC, packet.header, signed))
        assertNull(Sealer.openDirect(c, moved))
        assertNull(Sealer.openOpen(Packet(id, 5, Packet.OPEN, 0, signed)))
    }

    @Test
    fun `points outside the curve are refused`() {
        assertNull(Crypto.publicKey(ByteArray(33)))
        assertNull(Crypto.publicKey(byteArrayOf(2) + ByteArray(32) { -1 }))
        val good = (0..200).count { Crypto.publicKey(byteArrayOf(2) + ByteArray(31) + it.toByte()) != null }
        assertTrue(good in 60..140)
        repeat(50) {
            val k = Crypto.generate()
            assertEquals(32, k.privateRaw.size)
            val other = Crypto.generate()
            assertTrue(
                Crypto.agree(k.privateKey, Crypto.publicKey(other.publicRaw)!!)
                    .contentEquals(Crypto.agree(other.privateKey, Crypto.publicKey(k.publicRaw)!!)),
            )
        }
    }
}
