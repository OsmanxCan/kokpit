package com.ocbstd.kokpit.yanki

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Test

class ChatCoreTest {
    private val w = World()
    private val ayse = w.Phone("01", "Ayşe")
    private val can = w.Phone("02", "Can")
    private val yabanci = w.Phone("03", "Yabancı")

    private fun World.Phone.to(other: World.Phone, text: String) = chats.send("u:${other.id}", text)

    /** Contacts on both sides, met through the open room. */
    private fun befriend(a: World.Phone, b: World.Phone) {
        a.chats.addByCode("Kodum: ${b.chats.myCode} ekle")
        w.run()
        b.chats.addContact(a.id)
        w.run()
    }

    @Test
    fun `private message goes through a stranger who can't read it`() {
        w.connect(ayse, yabanci)
        w.connect(yabanci, can)
        w.run()
        befriend(ayse, can)
        val m = ayse.to(can, "gizli")
        w.run()
        assertEquals(listOf("gizli"), can.received)
        assertTrue(yabanci.received.isEmpty() && yabanci.db.people.isEmpty())
        assertTrue(m.id in ayse.db.delivered)
        assertEquals(2, can.db.messages.values.single().hops)
    }

    @Test
    fun `stranger becomes a request and gets no receipt until accepted`() {
        w.connect(yabanci, can)
        w.run()
        yabanci.chats.addByCode(can.chats.myCode)
        val m = yabanci.to(can, "merhaba")
        w.run()
        assertEquals(listOf(yabanci.id), can.requests)
        assertEquals(Trust.REQUEST, can.db.people[yabanci.id]!!.trust)
        assertEquals("Yabancı", can.db.people[yabanci.id]!!.shownName)
        assertTrue(yabanci.db.delivered.isEmpty())
        can.to(yabanci, "selam")
        w.run()
        assertEquals(Trust.CONTACT, can.db.people[yabanci.id]!!.trust)
        assertTrue(m.id in yabanci.db.delivered)
        assertEquals(listOf("selam"), yabanci.received)
    }

    @Test
    fun `blocked person is silent everywhere but still forwards`() {
        w.connect(ayse, yabanci)
        w.connect(yabanci, can)
        w.run()
        befriend(ayse, can)
        yabanci.say("reklam")
        w.run()
        can.chats.update(yabanci.id) { it.copy(trust = Trust.BLOCKED) }
        yabanci.say("reklam 2")
        yabanci.chats.addByCode(can.chats.myCode)
        yabanci.to(can, "reklam 3")
        ayse.to(can, "geldi mi")
        w.run()
        assertEquals(listOf("reklam", "geldi mi"), can.received)
        assertThrows(ChatException::class.java) { can.to(yabanci, "x") }
    }

    @Test
    fun `group works for members only and members can be added later`() {
        w.connect(ayse, can)
        w.connect(can, yabanci)
        w.run()
        befriend(ayse, can)
        val g = ayse.chats.createGroup("Aile", listOf(can.id))
        ayse.chats.send("g:$g", "bir")
        w.run()
        can.chats.send("g:$g", "iki")
        w.run()
        assertEquals(listOf("iki"), ayse.received)
        assertEquals(listOf("bir"), can.received)
        assertNull(yabanci.db.group(g))
        assertTrue(yabanci.received.isEmpty())

        befriend(can, yabanci)
        can.chats.addMembers(g, listOf(yabanci.id))
        w.run()
        // also reads what was said in the last three days, because it still carries those packets
        assertEquals(listOf("bir", "iki"), yabanci.received)
        yabanci.chats.send("g:$g", "üç")
        w.run()
        assertEquals(3, ayse.db.group(g)!!.members.size)
        assertEquals(listOf("iki", "üç"), ayse.received)
    }

    @Test
    fun `strangers can't put us in a group and outsiders can't write with a stolen key`() {
        w.connect(yabanci, can)
        w.connect(ayse, can)
        w.run()
        yabanci.chats.addByCode(can.chats.myCode)
        yabanci.chats.createGroup("Tuzak", listOf(can.id))
        w.run()
        assertTrue(can.db.groups.isEmpty())

        befriend(ayse, can)
        val g = ayse.chats.createGroup("Aile", listOf(can.id))
        w.run()
        yabanci.db.save(can.db.group(g)!!.copy(members = listOf(yabanci.id, can.id)))
        yabanci.chats.send("g:$g", "sahte")
        w.run()
        assertTrue(can.received.isEmpty())
    }

    @Test
    fun `writing works with nobody around and is delivered later`() {
        val first = w.connect(ayse, can)
        w.run()
        befriend(ayse, can)
        first.cut()
        w.run()
        val m = ayse.to(can, "sonra")
        w.clock += 3_600_000
        w.connect(can, ayse)
        w.run()
        assertEquals(listOf("sonra"), can.received)
        assertTrue(m.id in ayse.db.delivered)
    }

    @Test
    fun `receipt from someone else is ignored`() {
        w.connect(ayse, yabanci)
        w.run()
        befriend(ayse, yabanci)
        ayse.chats.addByCode(can.chats.myCode)
        val m = ayse.to(can, "ulaşmadı")
        val fake = Content.Receipt(listOf(MessageId(m.id.fromHex()))).encode()
        yabanci.core.publish(
            Sealer.direct(yabanci.identity, ayse.identity.public, MessageId(Crypto.randomBytes(16)), w.clock, 0, fake),
        )
        w.run()
        assertTrue(ayse.db.delivered.isEmpty())
    }

    @Test
    fun `content round trip and limits`() {
        val people = (1..Content.MAX_MEMBERS).map { Member(Identity.create().public, "ş".repeat(30)) }
        val invite = Content.Invite("07".repeat(16), ByteArray(32), "Mahalle", people)
        assertEquals(25, (Content.decode(invite.encode()) as Content.Invite).members.size)
        Sealer.direct(ayse.identity, can.identity.public, MessageId(ByteArray(16)), 1, 0, invite.encode()).encode()
        val raw = Content.Text("A", "b").encode()
        for (n in raw.indices) assertNull(Content.decode(raw.copyOf(n)))
        assertNull(Content.decode(raw + 0))
        assertTrue(!Content.validName("a\nb") && !Content.validName("a\u202eb") && Content.validName("👨‍👩‍👧 Aile"))
        assertThrows(ChatException::class.java) { ayse.chats.addByCode("kokpit:abc") }
        assertThrows(ChatException::class.java) { ayse.chats.addByCode(ayse.chats.myCode) }
        assertThrows(ChatException::class.java) { ayse.say("ş".repeat(1500)) }
    }
}
