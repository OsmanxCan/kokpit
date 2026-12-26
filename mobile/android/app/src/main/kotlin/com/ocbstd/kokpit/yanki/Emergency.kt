package com.ocbstd.kokpit.yanki

import kotlin.math.asin
import kotlin.math.atan2
import kotlin.math.cos
import kotlin.math.pow
import kotlin.math.roundToInt
import kotlin.math.sin
import kotlin.math.sqrt

class Place(val latitude: Double, val longitude: Double, val accuracyM: Int, val at: Long) {
    init {
        require(latitude in -90.0..90.0 && longitude in -180.0..180.0)
    }

    fun distanceKm(lat: Double, lon: Double): Double {
        val dLat = Math.toRadians(lat - latitude)
        val dLon = Math.toRadians(lon - longitude)
        val h = sin(dLat / 2).pow(2) + cos(Math.toRadians(latitude)) * cos(Math.toRadians(lat)) * sin(dLon / 2).pow(2)
        return 2 * 6371.0 * asin(sqrt(h.coerceIn(0.0, 1.0)))
    }

    /** Compass direction towards the other place, in Turkish. */
    fun directionTo(lat: Double, lon: Double): String {
        val p1 = Math.toRadians(latitude)
        val p2 = Math.toRadians(lat)
        val d = Math.toRadians(lon - longitude)
        val degrees = Math.toDegrees(atan2(sin(d) * cos(p2), cos(p1) * sin(p2) - sin(p1) * cos(p2) * cos(d)))
        return DIRECTIONS[((degrees + 360) / 45).roundToInt() % 8]
    }

    private companion object {
        val DIRECTIONS = listOf("kuzey", "kuzeydoğu", "doğu", "güneydoğu", "güney", "güneybatı", "batı", "kuzeybatı")
    }
}

enum class Condition { OK, HELP, NO_ANSWER }

/** What someone tells others about themselves in an emergency. */
class Status(
    val condition: Condition,
    /** Percent, or null when unknown. */
    val battery: Int?,
    /** How many people are together, 0 when not said. */
    val people: Int,
    val place: Place?,
    /** The id this phone advertises over Bluetooth, so that searchers can match signal and person. */
    val beacon: String,
    val name: String,
    val note: String,
) {
    val priority: Byte get() = if (condition == Condition.OK) Packet.SAFE else Packet.HELP

    /** The text shown in conversations, also in the browser. */
    fun describe(): String = buildList {
        add(
            when (condition) {
                Condition.OK -> "✅ İyiyim"
                Condition.HELP -> "🆘 Yardıma ihtiyacım var"
                Condition.NO_ANSWER -> "⚠️ Otomatik mesaj: deprem uyarısına cevap vermedim"
            },
        )
        if (people > 1) add("$people kişiyiz")
        if (note.isNotEmpty()) add(note)
        place?.let {
            val at = "%.5f,%.5f".format(java.util.Locale.ROOT, it.latitude, it.longitude)
            add("Konum (±${it.accuracyM} m): https://www.openstreetmap.org/?mlat=${at.replace(",", "&mlon=")}#map=18/${at.replace(",", "/")}")
        }
        battery?.let { add("Pil: %$it") }
    }.joinToString("\n")
}

/** The bytes a phone advertises: node id, flags, battery. The last two only while it needs help. */
class Beacon(val node: String, val help: Boolean, val battery: Int?) {
    companion object {
        private const val NODE = 8

        fun encode(node: String, help: Boolean, battery: Int?): ByteArray =
            if (help) node.fromHex() + byteArrayOf(1, (battery ?: 255).toByte()) else node.fromHex()

        /** Longer data comes from newer versions; what we know stays readable. */
        fun decode(raw: ByteArray): Beacon? {
            if (raw.size < NODE) return null
            return Beacon(
                raw.copyOf(NODE).toHex(), raw.size > NODE && raw[NODE].toInt() and 1 != 0,
                raw.getOrNull(NODE + 1)?.let { it.toInt() and 0xff }?.takeIf { it <= 100 },
            )
        }
    }
}

/** An earthquake from the server's list. */
class Quake(val id: String, val at: Long, val magnitude: Double, val latitude: Double, val longitude: Double, val place: String) {
    /**
     * Whether to ask "are you all right?" at this distance. A deliberately simple rule (about 30 km
     * for 5.0, 100 km for 6.0, 300 km for 7.0), not a damage estimate.
     */
    fun concerns(here: Place): Boolean =
        magnitude >= 5.0 && here.distanceKm(latitude, longitude) <= 10.0.pow(0.5 * magnitude - 1.0)
}

/** Shaking reported by this phone and its neighbours. One phone falling off a table is not an earthquake. */
class ShakeVote {
    private val votes = HashMap<String, Long>()

    /** Returns how many phones shook within the last seconds. */
    fun add(node: String, now: Long): Int {
        votes[node] = now
        votes.values.removeAll { now - it !in 0..WINDOW_MS }
        return votes.size
    }

    companion object {
        const val WINDOW_MS = 12_000L

        /** From this many on, emergency mode starts by itself. */
        const val SURE = 3
    }
}

/**
 * Recognises strong shaking of a phone that lies still, for example on a night table while
 * charging. Feed it about 50 accelerometer readings per second (m/s², [t] in milliseconds).
 */
class ShakeDetector {
    private var gx = 0.0
    private var gy = 0.0
    private var gz = 0.0
    private var ready = false
    private val sum = DoubleArray(3)
    private var summed = 0
    private val mean = DoubleArray(3)
    private var squares = 0.0
    private var count = 0
    private var windowStart = 0L
    private var calm = 0
    private var still: DoubleArray? = null
    private val recent = ArrayDeque<Boolean>()

    /** True once when shaking is recognised. */
    fun feed(t: Long, x: Double, y: Double, z: Double): Boolean {
        // Averaging 100 ms weakens the phone's own vibration motor; earthquakes move slower.
        sum[0] += x
        sum[1] += y
        sum[2] += z
        if (++summed < GROUP) return false
        val ax = sum[0] / GROUP
        val ay = sum[1] / GROUP
        val az = sum[2] / GROUP
        sum.fill(0.0)
        summed = 0
        if (!ready) {
            gx = ax
            gy = ay
            gz = az
            ready = true
            windowStart = t
        }
        mean[0] += ax
        mean[1] += ay
        mean[2] += az
        squares += ax * ax + ay * ay + az * az
        count++
        gx += (ax - gx) * FOLLOW
        gy += (ay - gy) * FOLLOW
        gz += (az - gz) * FOLLOW
        if (t - windowStart < WINDOW_MS) return false
        // Around the mean of this second only: a single bump must not echo in the seconds after it.
        val rms = sqrt((squares / count - mean.sumOf { (it / count).pow(2) }).coerceAtLeast(0.0))
        mean.fill(0.0)
        squares = 0.0
        count = 0
        windowStart = t
        return window(rms)
    }

    private fun window(rms: Double): Boolean {
        if (rms < CALM) {
            if (++calm >= CALM_WINDOWS) {
                still = doubleArrayOf(gx, gy, gz)
                recent.clear()
                return false
            }
        } else {
            calm = 0
        }
        val base = still ?: return false
        if (tilt(base) > MAX_TILT) { // somebody picked it up
            forget()
            return false
        }
        recent.addLast(rms > STRONG)
        if (recent.size > SPAN) recent.removeFirst()
        if (recent.count { it } < NEEDED) return false
        forget()
        return true
    }

    private fun forget() {
        still = null
        calm = 0
        recent.clear()
    }

    /** Degrees between the resting position and now. */
    private fun tilt(base: DoubleArray): Double {
        val dot = base[0] * gx + base[1] * gy + base[2] * gz
        val size = sqrt(base.sumOf { it * it }) * sqrt(gx * gx + gy * gy + gz * gz)
        return if (size == 0.0) 0.0 else Math.toDegrees(kotlin.math.acos((dot / size).coerceIn(-1.0, 1.0)))
    }

    private companion object {
        const val GROUP = 5
        const val FOLLOW = 0.04
        const val WINDOW_MS = 1000L
        const val CALM = 0.08
        const val CALM_WINDOWS = 20
        const val STRONG = 0.25
        const val SPAN = 4
        const val NEEDED = 3 // of four seconds
        const val MAX_TILT = 12.0
    }
}

/**
 * Recognises "three knocks, a pause, three knocks" on or near the phone, for someone who can't
 * reach the screen or speak. Feed it about 100 accelerometer readings per second.
 */
class KnockDetector {
    private var last: DoubleArray? = null
    private var lastSpike = -10_000L
    private val group = ArrayList<Long>()
    private var firstGroupAt = -1L

    /** True once when the pattern is complete. */
    fun feed(t: Long, x: Double, y: Double, z: Double): Boolean {
        val before = last
        last = doubleArrayOf(x, y, z)
        if (before == null) return false
        val jump = sqrt((x - before[0]).pow(2) + (y - before[1]).pow(2) + (z - before[2]).pow(2))
        if (jump > SPIKE && t - lastSpike > SAME_KNOCK_MS) {
            if (group.isNotEmpty() && t - group.last() > MAX_GAP_MS) group.clear()
            group.add(t)
            lastSpike = t
            if (group.size > 3) firstGroupAt = -1 // continuous banging is not the pattern
            return false
        }
        if (jump > SPIKE) lastSpike = t
        if (group.isEmpty() || t - group.last() <= MAX_GAP_MS) return false
        // The group ended.
        val good = group.size == 3 && even(group[1] - group[0], group[2] - group[1])
        val start = group.first()
        group.clear()
        if (!good) return false
        if (firstGroupAt >= 0 && start - firstGroupAt < PAIR_MS) {
            firstGroupAt = -1
            return true
        }
        firstGroupAt = start
        return false
    }

    private fun even(a: Long, b: Long) = minOf(a, b) >= MIN_GAP_MS && maxOf(a, b) <= minOf(a, b) * 2

    private companion object {
        const val SPIKE = 1.5
        const val SAME_KNOCK_MS = 120L
        const val MIN_GAP_MS = 180L
        const val MAX_GAP_MS = 1100L
        const val PAIR_MS = 15_000L
    }
}

/**
 * Decides what the phone does in an emergency. Everything that touches the phone goes through
 * [Actions]; this class only knows the order of things. Not thread safe.
 */
class EmergencyCore(private val now: () -> Long, private val actions: Actions) {
    enum class State {
        IDLE,

        /** "Are you all right?" is on screen and sounding. */
        ASKING,

        /** No answer came. The phone signals by itself. */
        SILENT,

        /** The user asked for help. */
        HELP,
    }

    interface Actions {
        /** Sound and full-screen question on or off. */
        fun ask(on: Boolean, reason: String)

        /** Help signal over Bluetooth, for searchers. */
        fun beacon(on: Boolean)
        fun report(condition: Condition, people: Int, note: String)
        fun changed()
    }

    var state = State.IDLE
        private set
    var reason = ""
        private set
    var since = 0L
        private set

    /** An exercise: everything looks the same but nobody is told. */
    var drill = false
        private set
    private var people = 0
    private var note = ""
    private var nextReport = 0L
    private var quietUntil = 0L
    private var autoReport = true

    /**
     * Something suggests an earthquake. [autoReport]: the user agreed that others are told when they
     * don't answer.
     */
    fun trigger(why: String, autoReport: Boolean, exercise: Boolean = false) {
        if (state != State.IDLE) {
            // A real event takes over a running exercise.
            if (!drill || exercise) return
            actions.beacon(false)
        } else if (!exercise && now() < quietUntil) {
            return
        }
        drill = exercise
        this.autoReport = autoReport
        go(State.ASKING, why)
        actions.ask(true, why)
    }

    fun fine(people: Int = 0, note: String = "") {
        val tell = !drill
        finish()
        if (tell) actions.report(Condition.OK, people, note)
    }

    fun help(people: Int = 0, note: String = "") {
        if (state == State.IDLE) drill = false
        if (state == State.ASKING) actions.ask(false, "")
        this.people = people
        this.note = note
        go(State.HELP, reason)
        if (!drill) actions.beacon(true)
        tell(Condition.HELP)
    }

    /** Ends without telling anyone, for a false alarm nobody heard about. */
    fun dismiss() = finish()

    fun knock() {
        if (state == State.ASKING || state == State.SILENT) help(people, "Vurarak yardım istedi")
    }

    /** The position became known or much better; tell it at the next [tick]. */
    fun improved() {
        nextReport = 0
    }

    fun tick() {
        when (state) {
            State.IDLE -> Unit
            State.ASKING -> if (now() - since >= ANSWER_MS) {
                actions.ask(false, "")
                if (drill || !autoReport) {
                    // Nothing leaves the phone without the user's agreement.
                    if (drill) finish() else silent(tell = false)
                } else {
                    silent(tell = true)
                }
            }
            State.SILENT -> if (autoReport && now() >= nextReport) tell(Condition.NO_ANSWER)
            State.HELP -> if (now() >= nextReport) tell(Condition.HELP)
        }
    }

    private fun silent(tell: Boolean) {
        go(State.SILENT, reason)
        actions.beacon(true)
        if (tell) tell(Condition.NO_ANSWER)
    }

    private fun tell(condition: Condition) {
        // Battery and place change; repeat often at first, then rarely to save power.
        nextReport = now() + if (now() - since < 3 * HOUR) HOUR / 2 else 3 * HOUR
        if (!drill) actions.report(condition, people, note)
    }

    private fun go(next: State, why: String) {
        state = next
        reason = why
        since = now()
        actions.changed()
    }

    private fun finish() {
        if (state == State.IDLE) return
        if (state == State.ASKING) actions.ask(false, "")
        actions.beacon(false)
        if (!drill) quietUntil = now() + QUIET_MS
        people = 0
        note = ""
        drill = false
        go(State.IDLE, "")
    }

    /** For surviving a restart of the app in the middle of an emergency. */
    fun save(): String = listOf(state.name, since, drill, autoReport, people, nextReport, reason.replace('|', ' '), note.replace('|', ' ')).joinToString("|")

    fun restore(saved: String) {
        val p = saved.split("|")
        if (p.size != 8 || state != State.IDLE) return
        val old = State.entries.firstOrNull { it.name == p[0] } ?: return
        if (old == State.IDLE || p[2].toBoolean()) return
        since = p[1].toLongOrNull() ?: return
        autoReport = p[3].toBoolean()
        people = p[4].toIntOrNull() ?: 0
        nextReport = p[5].toLongOrNull() ?: 0
        reason = p[6]
        note = p[7]
        state = old
        if (old == State.ASKING) actions.ask(true, reason) else actions.beacon(true)
        actions.changed()
    }

    companion object {
        const val ANSWER_MS = 3 * 60_000L
        private const val HOUR = 60 * 60_000L
        private const val QUIET_MS = 10 * 60_000L
    }
}
