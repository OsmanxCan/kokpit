package com.ocbstd.kokpit.yanki

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.util.Random
import kotlin.math.PI
import kotlin.math.sin

class EmergencyTest {
    private val gaziantep = Place(37.0662, 37.3833, 20, 1)

    // ---- reports -----------------------------------------------------------------------------

    private fun status(c: Condition, note: String = "") = Status(c, 35, 3, gaziantep, "0a".repeat(8), "Ayşe", note)

    @Test
    fun `call for help reaches contacts privately and strangers openly, and rings once`() {
        val w = World()
        val a = w.Phone("01", "Ayşe")
        val b = w.Phone("02", "Can")
        val c = w.Phone("03", "Yabancı")
        w.connect(a, b)
        w.connect(b, c)
        w.run()
        a.chats.addByCode(b.chats.myCode)
        w.run()
        b.chats.addContact(a.id)
        w.run()
        a.chats.report(status(Condition.HELP, "3. kat"), listOf("u:${b.id}", "g:yok"), open = true)
        w.run()
        assertEquals(1, b.statuses.size)
        assertEquals(1, c.statuses.size)
        val s = c.statuses.single()
        assertEquals("3. kat", s.note)
        assertEquals(37.0662, s.place!!.latitude, 1e-5)
        assertEquals(35, s.battery)
        assertTrue("37.06620" in s.describe() && "3 kişiyiz" in s.describe())
        // both the private and the open copy are in the conversations
        assertEquals(setOf("open", "u:${a.id}"), b.db.messages.values.map { it.chat }.toSet())

        // the all-clear stays private
        w.clock += 1000
        a.chats.report(status(Condition.OK), listOf("u:${b.id}"), open = false)
        w.run()
        assertEquals(Condition.OK, b.db.statuses[a.id]!!.status.condition)
        assertEquals(Condition.HELP, c.db.statuses[a.id]!!.status.condition)

        // a searcher makes the phone ring; others don't hear about it
        c.chats.ring(a.id)
        w.run()
        assertEquals(1, a.rings)
        assertEquals(0, b.rings)
    }

    @Test
    fun `chatter can't use the priority of a call for help`() {
        val w = World()
        val a = w.Phone("01")
        val b = w.Phone("02")
        w.connect(a, b)
        w.run()
        val id = MessageId(ByteArray(16) { 9 })
        a.core.publish(Sealer.open(a.identity, id, w.clock, Packet.HELP, Content.Text("A", "reklam").encode()))
        w.run()
        assertTrue(b.received.isEmpty() && !b.packets.has(id))
    }

    @Test
    fun `status round trip and malformed input`() {
        for (s in listOf(status(Condition.HELP, "not"), Status(Condition.OK, null, 0, null, "ff".repeat(8), "Can", ""))) {
            val raw = Content.Report(s).encode()
            val back = (Content.decode(raw) as Content.Report).status
            assertEquals(s.describe(), back.describe())
            assertEquals(s.beacon, back.beacon)
            for (n in raw.indices) assertNull(Content.decode(raw.copyOf(n)))
        }
        val bad = Content.Report(status(Condition.HELP)).encode().also { it[5] = 127 } // latitude out of range
        assertNull(Content.decode(bad))
    }

    // ---- distance ----------------------------------------------------------------------------

    @Test
    fun `earthquake concerns only those near enough`() {
        // Pazarcık, 6 February 2023
        val big = Quake("1", 0, 7.7, 37.288, 37.043, "Pazarcık")
        assertTrue(big.concerns(gaziantep))
        assertEquals(39.0, gaziantep.distanceKm(37.288, 37.043), 3.0)
        assertTrue(!Quake("2", 0, 7.0, 37.288, 37.043, "").concerns(Place(41.01, 28.97, 10, 1)))
        assertTrue(!Quake("3", 0, 4.9, 37.07, 37.38, "").concerns(gaziantep))
        assertTrue(!Quake("4", 0, 5.0, 37.6, 37.38, "").concerns(gaziantep))
        assertEquals("kuzeybatı", gaziantep.directionTo(37.288, 37.043))
        assertEquals("doğu", gaziantep.directionTo(37.0662, 38.0))
        assertEquals("kuzey", gaziantep.directionTo(38.0, 37.38))
    }

    // ---- shaking -----------------------------------------------------------------------------

    private val random = Random(5)

    /** Seconds of readings at 50 Hz; [move] adds to gravity. Returns when shaking was recognised. */
    private fun ShakeDetector.play(from: Double, seconds: Double, move: (Double) -> Triple<Double, Double, Double>): List<Double> {
        val hits = ArrayList<Double>()
        for (i in 0 until (seconds * 50).toInt()) {
            val t = from + i / 50.0
            val (x, y, z) = move(t - from)
            fun noise() = random.nextGaussian() * 0.03
            if (feed((t * 1000).toLong(), x + noise(), y + noise(), 9.81 + z + noise())) hits.add(t - from)
        }
        return hits
    }

    private val rest = { _: Double -> Triple(0.0, 0.0, 0.0) }

    @Test
    fun `strong shaking of a resting phone is recognised within seconds`() {
        for (hz in listOf(0.8, 1.5, 3.0, 4.4)) {
            val d = ShakeDetector()
            assertTrue(d.play(0.0, 40.0, rest).isEmpty())
            val hits = d.play(40.0, 20.0) { t -> Triple(sin(2 * PI * hz * t) * 1.2, sin(2 * PI * hz * 0.7 * t) * 0.8, 0.0) }
            assertEquals("$hz Hz", 1, hits.size)
            assertTrue("$hz Hz: ${hits[0]}", hits[0] < 6.0)
        }
    }

    @Test
    fun `everyday events are not earthquakes`() {
        val events: Map<String, (Double) -> Triple<Double, Double, Double>> = mapOf(
            "bump" to { t -> if (t < 0.6) Triple(4 * sin(30 * t), 3.0, 2.0) else Triple(0.0, 0.0, 0.0) },
            // A stronger motor can look like slow movement at 50 readings per second. That is why the
            // service doesn't listen while the phone rings, and why one phone never decides alone.
            "vibration motor" to { t -> Triple(sin(2 * PI * 173 * t), sin(2 * PI * 173 * t + 1), 0.0) },
            "picked up" to { t -> if (t < 1) Triple(6 * t, 3 * t, -4 * t) else Triple(6.0 + sin(5 * t), 3.0 + sin(4 * t), -4.0) },
            "heavy truck" to { t -> Triple(0.1 * sin(2 * PI * 8 * t), 0.0, 0.15 * sin(2 * PI * 9 * t)) },
        )
        for ((name, event) in events) {
            val d = ShakeDetector()
            d.play(0.0, 40.0, rest)
            assertEquals(name, emptyList<Double>(), d.play(40.0, 15.0, event))
        }
        // a phone in the pocket never lies still, so it never reports
        val walking = ShakeDetector()
        assertTrue(walking.play(0.0, 120.0) { t -> Triple(sin(12 * t) * 2, sin(6 * t), sin(12 * t) * 3) }.isEmpty())
    }

    @Test
    fun `one phone is not enough`() {
        val v = ShakeVote()
        assertEquals(1, v.add("a", 0))
        assertEquals(1, v.add("a", 1000))
        assertEquals(2, v.add("b", 2000))
        assertEquals(ShakeVote.SURE, v.add("c", 3000))
        assertEquals(1, v.add("d", 60_000))
    }

    @Test
    fun `shaking is told to neighbours only`() {
        val w = World()
        val (a, b, c) = listOf("01", "02", "03").map { w.Phone(it) }
        w.connect(a, b)
        w.connect(b, c)
        w.run()
        a.core.shaking()
        w.run()
        assertEquals(listOf("01".repeat(8)), b.shakes)
        assertTrue(c.shakes.isEmpty())
    }

    // ---- knocking ----------------------------------------------------------------------------

    /** Readings at 100 Hz with short spikes at the given milliseconds. */
    private fun knocks(vararg at: Int, length: Int = 12_000): Int {
        val d = KnockDetector()
        var hits = 0
        for (t in 0 until length step 10) {
            val near = at.firstOrNull { t in it until it + 30 }
            val z = if (near != null) 9.81 + 5.0 * (if ((t - near) / 10 % 2 == 0) 1 else -1) else 9.81
            fun noise() = random.nextGaussian() * 0.05
            if (d.feed(t.toLong(), noise(), noise(), z + noise())) hits++
        }
        return hits
    }

    @Test
    fun `three knocks twice call for help, other knocking does not`() {
        assertEquals(1, knocks(1000, 1500, 2000, 4500, 5000, 5500))
        assertEquals(1, knocks(1000, 1300, 1700, 4000, 4300, 4700))
        assertEquals(0, knocks(1000, 1500, 2000))
        assertEquals(0, knocks(1000, 1500, 4000, 4500))
        assertEquals(0, knocks(1000, 1400, 1800, 2200, 2600, 3000, 3400))
        assertEquals(0, knocks())
        assertEquals(0, knocks(1000, 1500, 2000, 21_000, 21_500, 22_000, length = 25_000))
    }

    // ---- the order of things -----------------------------------------------------------------

    private class Phone : EmergencyCore.Actions {
        var clock = 1_000_000L
        val did = ArrayList<String>()
        val core = EmergencyCore({ clock }, this)
        override fun ask(on: Boolean, reason: String) { did.add(if (on) "sor" else "sus") }
        override fun beacon(on: Boolean) { did.add(if (on) "sinyal" else "sinyal bitti") }
        override fun report(condition: Condition, people: Int, note: String) { did.add("$condition") }
        override fun changed() = Unit
        fun after(minutes: Int): List<String> {
            did.clear()
            repeat(minutes) {
                clock += 60_000
                core.tick()
            }
            return did.toList()
        }
    }

    @Test
    fun `no answer turns into a signal and a report, an answer ends it`() {
        val p = Phone()
        p.core.trigger("deprem", autoReport = true)
        assertEquals(listOf("sor"), p.did)
        assertEquals(emptyList<String>(), p.after(2))
        assertEquals(listOf("sus", "sinyal", "NO_ANSWER"), p.after(1))
        assertEquals(EmergencyCore.State.SILENT, p.core.state)
        assertEquals(listOf("NO_ANSWER", "NO_ANSWER"), p.after(60))
        assertTrue(p.after(24 * 60).size in 8..14)
        p.did.clear()
        p.core.fine()
        assertEquals(listOf("sinyal bitti", "OK"), p.did)
        // aftershocks right after the answer don't ask again
        p.did.clear()
        p.core.trigger("deprem", autoReport = true)
        assertTrue(p.did.isEmpty())
        p.clock += 11 * 60_000
        p.core.trigger("deprem", autoReport = true)
        assertEquals(listOf("sor"), p.did)
    }

    @Test
    fun `nothing leaves the phone without agreement or in an exercise`() {
        val p = Phone()
        p.core.trigger("deprem", autoReport = false)
        assertEquals(listOf("sus", "sinyal"), p.after(600))
        val q = Phone()
        q.core.trigger("tatbikat", autoReport = true, exercise = true)
        q.core.help()
        assertEquals(listOf("sor", "sus"), q.did)
        assertTrue(q.after(100).isEmpty())
        q.did.clear()
        q.core.fine()
        assertEquals(listOf("sinyal bitti"), q.did)
        // a real earthquake interrupts an exercise
        q.core.trigger("tatbikat", autoReport = true, exercise = true)
        q.core.trigger("deprem", autoReport = true)
        assertTrue(!q.core.drill && q.core.reason == "deprem")
    }

    @Test
    fun `knocking asks for help and a restart continues`() {
        val p = Phone()
        p.core.knock()
        assertTrue(p.did.isEmpty())
        p.core.trigger("deprem", autoReport = true)
        p.core.knock()
        assertEquals(listOf("sor", "sus", "sinyal", "HELP"), p.did)
        val again = Phone().also { it.clock = p.clock }
        again.core.restore(p.core.save())
        assertEquals(EmergencyCore.State.HELP, again.core.state)
        assertEquals(listOf("sinyal"), again.did)
        assertEquals(listOf("HELP"), again.after(30))
        val none = Phone()
        none.core.restore("bozuk")
        none.core.restore(Phone().core.save())
        assertEquals(EmergencyCore.State.IDLE, none.core.state)
    }

    @Test
    fun `a better position is told at once`() {
        val p = Phone()
        p.core.help()
        assertTrue(p.after(5).isEmpty())
        p.core.improved()
        assertEquals(listOf("HELP"), p.after(5))
    }

    @Test
    fun `advertised bytes`() {
        val node = "00112233445566ff"
        assertEquals(node, Beacon.encode(node, false, 50).toHex()) // the same as before emergency mode existed
        assertEquals(node + "0132", Beacon.encode(node, true, 50).toHex())
        val b = Beacon.decode(Beacon.encode(node, true, null) + byteArrayOf(9, 9))!!
        assertTrue(b.help && b.battery == null && b.node == node)
        assertTrue(!Beacon.decode(node.fromHex())!!.help)
        assertEquals(null, Beacon.decode(ByteArray(7)))
    }
}
