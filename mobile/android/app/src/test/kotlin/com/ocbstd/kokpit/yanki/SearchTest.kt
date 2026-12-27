package com.ocbstd.kokpit.yanki

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File
import java.net.HttpURLConnection
import java.net.InetAddress
import java.net.URL
import kotlin.math.pow

class SearchTest {
    private val beacon = "00112233445566ff"
    private val lat = 37.2
    private val lon = 37.0

    /** [x] metres east and [y] metres north of the calling phone. */
    private fun at(x: Double, y: Double, time: Long, accuracy: Int = 8) =
        Place(lat + y / 111_320, lon + x / (111_320 * kotlin.math.cos(Math.toRadians(lat))), accuracy, time)

    private fun rssi(x: Double, y: Double) = (-60 - 25 * kotlin.math.log10(kotlin.math.hypot(x, y).coerceAtLeast(1.0))).toInt()

    @Test
    fun `a passer-by tells little and the estimate is close`() {
        val sighter = Sighter()
        val sent = ArrayList<Sighting>()
        // Walks past at 12 m distance, hearing the phone every second.
        for (t in 0..100) {
            val x = -70 + t * 1.4
            sighter.hear(beacon, rssi(x, 12.0), at(x, 12.0, t * 1000L), t * 1000L)?.let(sent::add)
        }
        assertTrue("${sent.size} kayıt", sent.size in 3..6)
        val target = Target.estimate(sent).single()
        val error = Place(lat, lon, 1, 0).distanceKm(target.latitude, target.longitude) * 1000
        assertTrue("hata $error m, yarıçap ${target.radiusM}", error < 20 && error <= target.radiusM && target.radiusM < 50)
        assertEquals(sent.size, target.count)
    }

    @Test
    fun `standing still is told once`() {
        val sighter = Sighter()
        val n = (0..1200).count { sighter.hear(beacon, -70, at(5.0, 5.0, it * 1000L), it * 1000L) != null }
        assertEquals(1, n)
        assertNull(sighter.hear("aa".repeat(8), -70, null, 0))
        assertNull(sighter.hear("aa".repeat(8), -70, at(0.0, 0.0, 0, accuracy = 500), 0))
        assertNull(sighter.hear("aa".repeat(8), -70, at(0.0, 0.0, 0), 60_000)) // an old position
        assertNotNull(sighter.hear("aa".repeat(8), -70, at(0.0, 0.0, 60_000), 60_000))
    }

    @Test
    fun `sightings travel anonymously and can't pose as chatter`() {
        val w = World()
        val (a, b, c) = listOf(w.Phone("aa"), w.Phone("bb"), w.Phone("cc"))
        w.connect(a, b)
        w.connect(b, c)
        w.run()
        a.chats.sighted(Sighting(beacon, at(3.0, 4.0, w.clock), -71, w.clock))
        w.run()
        val got = c.db.sightings.values.single()
        assertEquals(beacon, got.beacon)
        assertEquals(-71, got.rssi)
        assertTrue(c.db.people.isEmpty() && b.db.people.isEmpty())
        // The packet was not signed with the passer-by's own key.
        val packet = a.packets.all.values.single()
        assertFalse(Sealer.openOpen(packet)!!.sender.id == a.id)
        val wrong = Sealer.open(a.identity, MessageId(Crypto.randomBytes(16)), w.clock, Packet.HELP, Content.Seen(beacon, got.place, -71).encode())
        assertFalse(c.chats.accept(wrong))
    }

    @Test
    fun `roll call`() {
        val w = World()
        val (a, b, c) = listOf(w.Phone("aa", "Ayşe"), w.Phone("bb", "Can"), w.Phone("cc", "Ece"))
        w.connect(a, b)
        w.connect(a, c)
        w.run()
        for ((x, y) in listOf(a to b, a to c)) {
            x.chats.addByCode(y.chats.myCode)
            w.run()
            y.chats.addContact(x.id)
            w.run()
        }
        val g = a.chats.createGroup("Çınar Apt", listOf(b.id))
        w.run()
        b.chats.setHousehold(g, "3. kat 7", 4, "bodrumda kedi var")
        a.chats.setHousehold(g, "1. kat 2", 2, "")
        w.run()
        assertEquals("3. kat 7", a.db.household(g, b.id)!!.flat)
        // Who joins later learns about everyone: the others notice the bigger group.
        w.clock += 1000
        a.chats.addMembers(g, listOf(c.id))
        w.run()
        assertEquals(2, c.db.homes.size)
        assertEquals(4, c.db.household(g, b.id)!!.people)

        w.clock += 1000
        a.chats.startRollCall(g)
        w.run()
        assertEquals(listOf("Ayşe Çınar Apt"), b.rollCalls)
        assertTrue(a.rollCalls.isEmpty())
        w.clock += 1000
        b.chats.report(Status(Condition.OK, 50, 4, null, "aa".repeat(8), "Can", ""), listOf("g:$g"), open = false)
        a.chats.mark(g, c.id, fine = false)
        w.run()
        fun roster(p: World.Phone) = RosterRow.build(
            p.db.group(g)!!.members, p.db.homes.values.toList(), p.db.statuses.values.toList(), p.db.marks.values.toList(), p.db.calls[g], w.clock,
        )
        for (p in listOf(a, b, c)) {
            val rows = roster(p)
            assertEquals(listOf(c.id, a.id, b.id), rows.map { it.personId })
            assertEquals(listOf("HELP", "UNKNOWN", "OK"), rows.map { it.state.name })
            assertEquals(a.id, rows[0].byId)
        }
        // A stranger's household is not taken.
        a.db.save(a.db.group(g)!!.copy(members = listOf(a.id, b.id)))
        a.db.homes.clear()
        w.clock += 1000
        c.chats.setHousehold(g, "9", 1, "")
        w.run()
        assertNull(a.db.household(g, c.id))
    }

    @Test
    fun `answers from before the roll call`() {
        val hour = 3_600_000L
        fun status(at: Long) = listOf(PersonStatus("a", Status(Condition.OK, null, 1, null, "aa".repeat(8), "A", ""), at, false))
        fun state(at: Long, call: Long?, now: Long) =
            RosterRow.build(listOf("a"), emptyList(), status(at), emptyList(), call?.let { RollCall("g", "b", it) }, now).single().state
        assertEquals(RosterRow.State.OK, state(100 * hour, null, 110 * hour))
        assertEquals(RosterRow.State.UNKNOWN, state(100 * hour, null, 130 * hour))
        assertEquals(RosterRow.State.OK, state(100 * hour, 100 * hour + 60_000, 101 * hour))
        assertEquals(RosterRow.State.UNKNOWN, state(100 * hour, 105 * hour, 106 * hour))
    }

    @Test
    fun `new contents survive the trip`() {
        val home = Content.decode(Content.Home("Can", "Zemin", 3, "çıkış arka kapıda").encode()) as Content.Home
        assertEquals(listOf("Can", "Zemin", 3, "çıkış arka kapıda"), listOf(home.name, home.flat, home.people, home.note))
        val about = Content.decode(Content.About("Can", "ab".repeat(16), true).encode()) as Content.About
        assertTrue(about.fine && about.personId == "ab".repeat(16))
        val seen = Content.Seen(beacon, Place(-33.5, -70.6, 12, 5), -101).encode()
        assertEquals(-101, (Content.decode(seen) as Content.Seen).rssi)
        for (n in seen.indices) assertNull(Content.decode(seen.copyOf(n)))
    }

    @Test
    fun `file server gives only its file`() {
        val file = File.createTempFile("kokpit", ".apk").apply { writeBytes(ByteArray(300_000) { it.toByte() }) }
        val server = FileServer(file, "Kokpit.apk", "<h1>Kokpit</h1>", InetAddress.getByName("127.0.0.1")).also { it.start() }
        try {
            fun get(path: String) = URL(server.url.dropLast(1) + path).openConnection() as HttpURLConnection
            assertEquals("<h1>Kokpit</h1>", get("/").inputStream.reader().readText())
            assertEquals(file.readBytes().toList(), get("/Kokpit.apk").inputStream.readBytes().toList())
            for (path in listOf("/../etc/passwd", "/etc/passwd", "//Kokpit.apk", "/%2e%2e/x")) assertEquals(404, get(path).responseCode)
            Thread.sleep(100)
            assertEquals(1, server.finished)
        } finally {
            server.stop()
            file.delete()
        }
    }

    @Test
    fun `qr codes`() {
        val out = System.getenv("YANKI_QR") ?: return
        val texts = listOf("a", "http://192.168.43.1:41235/", "WIFI:T:WPA;S:AndroidShare_1234;P:abc\\;def123;;", "kokpit:" + "0f".repeat(130)) +
            (1..40).map { "x".repeat((it * 1.0).pow(2.1).toInt() + it * 9) + it }
        File(out).writeText(texts.joinToString("\n") { t -> t + "\t" + QrCode.encode(t).joinToString("/") { r -> r.joinToString("") { if (it) "1" else "0" } } })
    }
}
