package com.ocbstd.kokpit.yanki

import kotlin.math.PI
import kotlin.math.cos
import kotlin.math.max
import kotlin.math.pow

/** Somewhere a call for help was heard over Bluetooth. Anonymous: it doesn't say by whom. */
class Sighting(val beacon: String, val place: Place, val rssi: Int, val at: Long) {
    /**
     * Rough distance in metres. Walls and rubble weaken a signal a lot, so this is an upper guess
     * in the open and tells little below ground.
     */
    val distanceM: Double get() = 10.0.pow((-60.0 - rssi) / 25.0).coerceIn(1.0, 200.0)
}

/** Decides which of the many signals a passing phone hears are worth telling others. */
class Sighter {
    private class Sent(val place: Place, val rssi: Int, val at: Long)

    private val sent = HashMap<String, ArrayDeque<Sent>>()

    fun hear(beacon: String, rssi: Int, here: Place?, now: Long): Sighting? {
        if (here == null || here.accuracyM > MAX_ERROR_M || now - here.at !in 0..FRESH_MS) return null
        val list = sent.getOrPut(beacon) { ArrayDeque() }
        while (list.isNotEmpty() && now - list.first().at > REMEMBER_MS) list.removeFirst()
        if (list.size >= MAX_PER_HOUR || list.isNotEmpty() && now - list.last().at < PAUSE_MS) return null
        // Another place, or clearly closer to the phone than before.
        val near = list.filter { it.place.distanceKm(here.latitude, here.longitude) * 1000 < STEP_M }
        if (near.isNotEmpty() && near.none { now - it.at < REPEAT_MS && rssi >= it.rssi + LOUDER } &&
            near.any { now - it.at < REPEAT_MS }
        ) {
            return null
        }
        list.addLast(Sent(here, rssi, now))
        if (sent.size > 200) sent.remove(sent.keys.first { it != beacon })
        return Sighting(beacon, here, rssi, now)
    }

    companion object {
        const val MAX_ERROR_M = 60
        private const val FRESH_MS = 20_000L
        private const val STEP_M = 15.0
        private const val LOUDER = 8
        private const val PAUSE_MS = 20_000L
        private const val REPEAT_MS = 30 * 60_000L
        private const val REMEMBER_MS = 60 * 60_000L
        private const val MAX_PER_HOUR = 30
    }
}

/** Where a calling phone probably is, from everything that was heard of it. */
class Target(
    val beacon: String, val latitude: Double, val longitude: Double, val radiusM: Int, val count: Int, val lastAt: Long,
    val strongest: Int,
) {
    companion object {
        fun estimate(sightings: List<Sighting>): List<Target> = sightings.groupBy { it.beacon }.map { (beacon, list) ->
            val first = list.first().place
            // Metres around the first place; exact enough for a search area.
            val east = 111_320.0 * cos(first.latitude * PI / 180)
            var weights = 0.0
            var x = 0.0
            var y = 0.0
            for (s in list) {
                val w = 1 / (s.distanceM.pow(2) + max(s.place.accuracyM, 3).toDouble().pow(2))
                weights += w
                x += w * (s.place.longitude - first.longitude) * east
                y += w * (s.place.latitude - first.latitude) * 111_320.0
            }
            Target(
                beacon, first.latitude + y / weights / 111_320.0, first.longitude + x / weights / max(east, 1.0),
                max(10.0, list.minOf { it.distanceM + it.place.accuracyM }).toInt(), list.size, list.maxOf { it.at },
                list.maxOf { it.rssi },
            )
        }.sortedByDescending { it.lastAt }
    }
}

/** What a member told the group about their home before anything happened. */
class Household(val groupId: String, val personId: String, val flat: String, val people: Int, val note: String, val at: Long)

/** A volunteer's word about a member whose phone is silent: "I saw them, they are fine" or "missing". */
class Mark(val groupId: String, val personId: String, val fine: Boolean, val byId: String, val at: Long)

/** The last time someone asked the whole group how they are. */
class RollCall(val groupId: String, val byId: String, val at: Long)

/** One line of a roll call. */
class RosterRow(val personId: String, val household: Household?, val state: State, val at: Long?, val byId: String?, val note: String) {
    /** In the order in which they need attention. */
    enum class State { HELP, NO_ANSWER, UNKNOWN, OK }

    companion object {
        /** Without a roll call the last day counts. */
        private const val RECENT_MS = 24 * 60 * 60_000L

        /** Who answered shortly before the question needn't answer again. */
        private const val EARLY_MS = 60 * 60_000L

        fun build(
            members: List<String>, households: List<Household>, statuses: List<PersonStatus>, marks: List<Mark>, call: RollCall?, now: Long,
        ): List<RosterRow> {
            val since = if (call != null && now - call.at < 3 * RECENT_MS) call.at - EARLY_MS else now - RECENT_MS
            val rows = members.map { id ->
                val home = households.firstOrNull { it.personId == id }
                val said = statuses.firstOrNull { it.personId == id && it.at >= since }
                val mark = marks.filter { it.personId == id && it.at >= since }.maxByOrNull { it.at }
                if (mark != null && (said == null || mark.at > said.at)) {
                    RosterRow(id, home, if (mark.fine) State.OK else State.HELP, mark.at, mark.byId, "")
                } else if (said != null) {
                    val state = when (said.status.condition) {
                        Condition.OK -> State.OK
                        Condition.HELP -> State.HELP
                        Condition.NO_ANSWER -> State.NO_ANSWER
                    }
                    RosterRow(id, home, state, said.at, null, said.status.note)
                } else {
                    RosterRow(id, home, State.UNKNOWN, null, null, "")
                }
            }
            return rows.sortedWith(compareBy({ it.state }, { flatOrder(it.household?.flat) }, { it.household?.flat }))
        }

        /** "3. kat 12" after "3. kat 2". */
        private fun flatOrder(flat: String?): Long {
            val numbers = Regex("\\d{1,4}").findAll(flat ?: return Long.MAX_VALUE).map { it.value.toLong() }.take(3).toList()
            return numbers.fold(0L) { a, n -> a * 10_000 + n }
        }
    }
}
