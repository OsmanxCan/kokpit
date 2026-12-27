package com.ocbstd.kokpit.yanki

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.util.Random

internal class MemoryPackets : PacketStore {
    val all = LinkedHashMap<MessageId, Packet>()
    override fun add(packet: Packet, own: Boolean) = all.putIfAbsent(packet.id, packet) == null
    override fun has(id: MessageId) = id in all
    override fun waiting(since: Long, limit: Int) = all.values.filter { it.createdAt >= since }
        .sortedWith(compareByDescending<Packet> { it.priority }.thenByDescending { it.createdAt }).take(limit)
}

internal class MemoryChats : ChatStore {
    val people = HashMap<String, Person>()
    val groups = LinkedHashMap<String, Group>()
    val messages = LinkedHashMap<String, ChatMessage>()
    val delivered = HashSet<String>()
    val statuses = HashMap<String, PersonStatus>()
    override fun save(status: PersonStatus): Boolean {
        if ((statuses[status.personId]?.at ?: -1) >= status.at) return false
        statuses[status.personId] = status
        return true
    }
    val sightings = LinkedHashMap<String, Sighting>()
    val homes = HashMap<String, Household>()
    val marks = HashMap<String, Mark>()
    val calls = HashMap<String, RollCall>()
    override fun save(id: String, sighting: Sighting) { sightings.putIfAbsent(id, sighting) }
    override fun save(household: Household) {
        val key = household.groupId + household.personId
        if ((homes[key]?.at ?: -1) < household.at) homes[key] = household
    }
    override fun household(groupId: String, personId: String) = homes[groupId + personId]
    override fun save(mark: Mark) { if ((marks[mark.personId]?.at ?: -1) < mark.at) marks[mark.personId] = mark }
    override fun save(call: RollCall): Boolean {
        if ((calls[call.groupId]?.at ?: -1) >= call.at) return false
        calls[call.groupId] = call
        return true
    }
    override fun person(id: String) = people[id]
    override fun save(person: Person) { people[person.id] = person }
    override fun group(id: String) = groups[id]
    override fun groups() = groups.values.toList()
    override fun save(group: Group) { groups[group.id] = group }
    override fun add(message: ChatMessage) = messages.putIfAbsent(message.id, message) == null
    override fun delivered(messageId: String, chat: String) {
        if (messages[messageId]?.let { it.own && it.chat == chat } == true) delivered.add(messageId)
    }
    override fun received(chat: String, limit: Int) =
        messages.values.filter { it.chat == chat && !it.own }.map { MessageId(it.id.fromHex()) }.takeLast(limit)
}

/** Phones joined by simulated connections that deliver in small chunks. */
internal class World(val chunk: Int = 20) {
    var clock = 1_800_000_000_000L
    var delivered = 0
    private val queue = ArrayDeque<() -> Unit>()
    private var linkNo = 0

    inner class Phone(node: String, val name: String = "Kişi$node") : MeshCore.Listener, ChatCore.Listener {
        val identity = Identity.create()
        val id get() = identity.public.id
        val packets = MemoryPackets()
        val db = MemoryChats()
        val received = ArrayList<String>()
        val requests = ArrayList<String>()
        val core = MeshCore(node.repeat(8), packets, { clock }, this)
        val chats = ChatCore(
            identity, db, { name }, { clock }, core::publish,
            { packets.all.values.filter { it.kind == Packet.GROUP } }, this,
        )
        val bodies get() = db.messages.values.map { it.body }
        override fun accept(packet: Packet) = chats.accept(packet)
        override fun onPacket(packet: Packet) = chats.handle(packet)
        override fun onPeersChanged() = Unit
        val shakes = ArrayList<String>()
        val statuses = ArrayList<Status>()
        var rings = 0
        override fun onShake(node: String) { shakes.add(node) }
        override fun onStatus(person: Person, status: Status) { statuses.add(status) }
        val rollCalls = ArrayList<String>()
        override fun onRollCall(person: Person, group: Group, at: Long) { rollCalls.add("${person.name} ${group.title}") }
        override fun onSearch() = Unit
        override fun onRing() { rings++ }
        override fun log(text: String) = Unit
        override fun onMessage(message: ChatMessage) {
            if (!message.own) received.add(message.body)
        }
        override fun onRequest(person: Person) { requests.add(person.id) }
        override fun onChanged() = Unit
        fun say(text: String) = chats.send(ChatCore.OPEN_ROOM, text)
    }

    inner class Wire(val a: Phone, val b: Phone) {
        private val no = linkNo++
        var up = true
        val ends = listOf(End(a, true), End(b, false))

        inner class End(val owner: Phone, override val outgoing: Boolean) : Link {
            override val id = "wire$no-$outgoing"
            override fun send(bytes: ByteArray) {
                val other = ends.first { it !== this }
                for (part in bytes.toList().chunked(chunk)) {
                    queue.add {
                        if (up) {
                            delivered++
                            other.owner.core.received(other.id, part.toByteArray())
                        }
                    }
                }
            }
            override fun close(reason: String) = cut()
        }

        fun cut() {
            if (!up) return
            up = false
            queue.add { ends.forEach { it.owner.core.closed(it.id) } }
        }
    }

    fun connect(a: Phone, b: Phone): Wire {
        val wire = Wire(a, b)
        wire.ends.forEach { it.owner.core.opened(it) }
        return wire
    }

    fun run(limit: Int = Int.MAX_VALUE) {
        var n = 0
        while (queue.isNotEmpty() && n++ < limit) queue.removeFirst()()
    }
}

class MeshCoreTest {
    @Test
    fun `message crosses a long chain without a hop limit`() {
        val w = World()
        val phones = (0 until 12).map { w.Phone("%02x".format(it + 1)) }
        phones.zipWithNext().forEach { (a, b) -> w.connect(a, b) }
        w.run()
        phones.first().say("merhaba 👋 ığüşöç")
        w.run()
        for (p in phones.drop(1)) assertEquals(listOf("merhaba 👋 ığüşöç"), p.received)
        assertEquals(11, phones.last().db.messages.values.single().hops)
    }

    @Test
    fun `everyone connected to everyone gets each message once and traffic stops`() {
        val w = World()
        val phones = (1..6).map { w.Phone("%02x".format(it)) }
        for (i in phones.indices) for (j in i + 1 until phones.size) w.connect(phones[i], phones[j])
        w.run()
        phones.forEachIndexed { i, p -> p.say("mesaj $i") }
        w.run()
        for ((i, p) in phones.withIndex()) {
            assertEquals(5, p.received.size)
            assertEquals(6, p.bodies.toSet().size)
            assertTrue("mesaj $i" !in p.received)
        }
        val before = w.delivered
        w.run()
        assertEquals(before, w.delivered)
    }

    @Test
    fun `a walking phone carries messages between phones that never meet`() {
        val w = World()
        val (home, walker, rubble) = listOf("01", "02", "03").map { w.Phone(it) }
        rubble.say("yardım")
        val first = w.connect(walker, rubble)
        w.run()
        first.cut()
        w.run()
        w.clock += 3_600_000
        w.connect(home, walker)
        w.run()
        assertEquals(listOf("yardım"), home.received)
        assertEquals(listOf("yardım"), walker.received)
    }

    @Test
    fun `transfer cut in the middle continues at the next meeting`() {
        val w = World()
        val a = w.Phone("01")
        val b = w.Phone("02")
        repeat(30) { a.say("uzun mesaj $it " + "x".repeat(200)) }
        val wire = w.connect(a, b)
        w.run(200)
        wire.cut()
        w.run()
        assertTrue(b.received.size in 1..29)
        w.connect(b, a)
        w.run()
        assertEquals(30, b.received.size)
        assertEquals(30, b.bodies.toSet().size)
    }

    @Test
    fun `old messages are kept but no longer passed on`() {
        val w = World()
        val a = w.Phone("01")
        val b = w.Phone("02")
        a.say("eski")
        w.clock += MeshCore.LIFETIME_MS + 1
        a.say("yeni")
        w.connect(a, b)
        w.run()
        assertEquals(listOf("yeni"), b.received)
        assertEquals(listOf("eski", "yeni"), a.bodies)
    }

    @Test
    fun `two connections between the same phones become one`() {
        val w = World()
        val a = w.Phone("01")
        val b = w.Phone("02")
        val fromA = w.connect(a, b)
        val fromB = w.connect(b, a)
        w.run()
        assertTrue(!fromA.up && fromB.up)
        assertEquals(1, a.core.connectedNodes.size)
        a.say("tek")
        w.run()
        assertEquals(listOf("tek"), b.received)
    }

    @Test
    fun `random bytes never crash and only close that link`() {
        val random = Random(7)
        repeat(3000) {
            val w = World()
            val a = w.Phone("01")
            val b = w.Phone("02")
            val wire = w.connect(a, b)
            if (it % 2 == 0) w.run()
            val junk = ByteArray(random.nextInt(80)).also { bytes -> random.nextBytes(bytes) }
            if (it % 3 == 0 && junk.isNotEmpty()) junk[0] = Frame.MESSAGE
            a.core.received(wire.ends[0].id, junk)
            w.run()
            a.say("hâlâ çalışıyor")
            assertTrue("hâlâ çalışıyor" in a.bodies)
        }
    }

    @Test
    fun `packet rejects malformed input`() {
        val raw = Packet(MessageId(ByteArray(16)), 1, Packet.GROUP, Packet.HELP, byteArrayOf(5), 3).encode()
        assertTrue(raw.contentEquals(Packet.decode(raw)!!.encode()))
        for (n in raw.indices) assertNull(Packet.decode(raw.copyOf(n)))
        assertNull(Packet.decode(raw.copyOf().also { it[0] = 9 }))
        assertNull(Packet.decode(raw.copyOf().also { it[26] = 7 }))
        assertNull(Packet.decode(raw.copyOf().also { it[27] = -1 }))
        assertNull(Packet.decode(ByteArray(5000) { 1 }))
    }

    @Test
    fun `calls for help are sent before chat`() {
        val w = World(chunk = 4096)
        val a = w.Phone("01")
        val b = w.Phone("02")
        val order = ArrayList<Byte>()
        a.say("sohbet 1")
        w.clock += 1
        val help = Content.Report(Status(Condition.HELP, 40, 1, null, "00".repeat(8), "A", "")).encode()
        a.core.publish(Sealer.open(a.identity, MessageId(ByteArray(16)), w.clock, Packet.HELP, help))
        w.clock += 1
        a.say("sohbet 2")
        w.connect(a, b)
        w.run()
        b.packets.all.values.mapTo(order) { it.priority }
        assertEquals(listOf(Packet.HELP, Packet.CHAT, Packet.CHAT), order)
    }

    @Test
    fun `a phone that floods is cut off`() {
        val w = World(chunk = 4096)
        val bad = w.Phone("01")
        val b = w.Phone("02")
        val wire = w.connect(bad, b)
        w.run()
        repeat(MeshCore.MAX_PER_WINDOW + 200) {
            bad.core.publish(Packet(MessageId(Crypto.randomBytes(16)), w.clock, Packet.DIRECT, 0, ByteArray(60)))
        }
        w.run()
        assertTrue(!wire.up)
        assertEquals(MeshCore.MAX_PER_WINDOW, b.packets.all.size)
    }

    @Test
    fun `chunk queue keeps every byte in order`() {
        val random = Random(3)
        for (size in listOf(20, 182, 512)) {
            val queue = ChunkQueue()
            val sent = (0 until 50).map { ByteArray(random.nextInt(700)).also { b -> random.nextBytes(b) } }
            sent.forEach { queue.add(it) }
            var got = ByteArray(0)
            while (!queue.isEmpty) {
                val part = queue.next(size)!!
                assertTrue(part.size in 1..size)
                got += part
            }
            assertNull(queue.next(size))
            assertTrue(sent.fold(ByteArray(0)) { a, b -> a + b }.contentEquals(got))
        }
    }
}
