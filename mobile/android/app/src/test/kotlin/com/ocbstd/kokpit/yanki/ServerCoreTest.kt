package com.ocbstd.kokpit.yanki

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.util.Random

internal class MemoryServer : ServerStore {
    var chats = emptyList<ServerChat>()
    var people = emptyMap<String, String>()
    val messages = LinkedHashMap<String, ChatMessage>()
    val reached = HashSet<String>()
    override fun serverChats() = chats
    override fun replaceServer(chats: List<ServerChat>, people: Map<String, String>) {
        this.chats = chats
        this.people = people
    }
    override fun userOf(identity: String) = people[identity]
    override fun add(message: ChatMessage) = messages.putIfAbsent(message.id, message) == null
    override fun reached(messageId: String, body: String?) {
        reached.add(messageId)
        messages[messageId]?.let { if (body != null) messages[messageId] = it.copy(body = body) }
    }
}

class ServerCoreTest {
    private val server = Identity.create()
    private val key = ByteArray(32) { 5 }
    private val group = "0a".repeat(16)

    private inner class User(val id: String) : ServerCore.Listener {
        val identity = Identity.create()
        val store = MemoryServer()
        val out = ArrayList<Packet>()
        val stored = ArrayList<Packet>()
        val rang = ArrayList<String>()
        val core = ServerCore(identity, server.public, id, { "Takma $id" }, store, { 1000 }, { out.add(it) }, { stored }, this)
        override fun onMessage(message: ChatMessage) { if (!message.own) rang.add(message.body) }
        override fun onChanged() = Unit
        val bodies get() = store.messages.values.map { it.body }
    }

    private val a = User("u_a")
    private val b = User("u_b")
    private val stranger = User("u_x")

    private fun join(vararg users: User, members: List<User> = listOf(a, b)) {
        val chat = ServerChat(7, "Aile", false, members.map { ServerMember(it.id, "Ad ${it.id}") }, listOf(ServerKey(group, key, true)))
        val people = members.associate { it.identity.public.raw.toHex() to it.id }
        users.forEach { it.core.update(listOf(chat), people) }
    }

    @Test
    fun `offline message reaches a member and later the server without doubling`() {
        join(a, b)
        val sent = a.core.send("s:7", "yardım")
        assertTrue(b.core.handle(a.out.single()))
        assertEquals("Ad u_a", b.store.messages.values.single().senderName)
        // the server's copy of the same message
        val copy = ServerMessage(sent.id, 7, "u_a", "Ad u_a", "yardım", false, false, 0, sent.createdAt)
        b.core.news(listOf(copy), quiet = false)
        a.core.news(listOf(copy), quiet = false)
        assertEquals(listOf("yardım"), b.bodies)
        assertEquals(listOf("yardım"), a.bodies)
        assertEquals(listOf("yardım"), b.rang)
        assertTrue(sent.id in a.store.reached)
    }

    @Test
    fun `relayed message needs the server's signature`() {
        join(a, b)
        val content = Content.Relayed("u_b", "Can", "geliyoruz").encode()
        val real = Sealer.group(server, group, key, MessageId(ByteArray(16) { 1 }), 5, 0, content)
        val fake = Sealer.group(b.identity, group, key, MessageId(ByteArray(16) { 2 }), 5, 0, content)
        a.core.handle(fake)
        a.core.handle(real)
        a.core.handle(real)
        assertEquals(listOf("geliyoruz"), a.bodies)
        assertEquals("u_b", a.store.messages.values.single().senderId)
    }

    @Test
    fun `someone who is not a member can't write even with the key`() {
        join(a, stranger)
        stranger.core.send("s:7", "ben de üyeyim")
        assertTrue(a.core.handle(stranger.out.single()))
        assertTrue(a.bodies.isEmpty())
    }

    @Test
    fun `packets that came before the key are read once it arrives`() {
        join(a)
        a.core.send("s:7", "erken")
        b.stored.addAll(a.out)
        assertTrue(!b.core.handle(a.out.single()))
        join(b)
        assertEquals(listOf("erken"), b.bodies)
    }

    @Test
    fun `first load is quiet and edits replace the text`() {
        join(a)
        fun m(body: String, deleted: Boolean = false, files: Int = 0) =
            ServerMessage("aa".repeat(16), 7, "u_b", "Can", body, false, deleted, files, 5)
        a.core.news(listOf(m("ilk")), quiet = true)
        assertTrue(a.rang.isEmpty())
        a.core.news(listOf(m("düzeltildi")), quiet = false)
        assertEquals(listOf("düzeltildi"), a.bodies)
        a.core.news(listOf(m("", deleted = true)), quiet = false)
        assertEquals(listOf("Bu mesaj silindi"), a.bodies)
        assertTrue(a.rang.isEmpty())
        a.core.news(listOf(ServerMessage("bb".repeat(16), 7, "u_b", "Can", "", false, false, 0, 6)), quiet = false)
        assertEquals(1, a.bodies.size)
    }

    @Test
    fun `base64 matches the standard one`() {
        val random = Random(1)
        for (n in 0..100) {
            val data = ByteArray(n).also { random.nextBytes(it) }
            val text = java.util.Base64.getEncoder().encodeToString(data)
            assertEquals(text, Base64.encode(data))
            assertTrue(data.contentEquals(Base64.decode(text)!!))
        }
        for (bad in listOf("a", "ab*=", "====", "a===")) assertNull(bad, Base64.decode(bad))
    }

    @Test
    fun `server address`() {
        assertEquals("https://kokpit.ornek.com", ServerApi.cleanUrl(" kokpit.ornek.com/ "))
        assertEquals("https://1.2.3.4:8443", ServerApi.cleanUrl("https://1.2.3.4:8443"))
        for (bad in listOf("http://ornek.com", "ornek.com/yol", "a b", "")) assertNull(bad, ServerApi.cleanUrl(bad))
    }
}
