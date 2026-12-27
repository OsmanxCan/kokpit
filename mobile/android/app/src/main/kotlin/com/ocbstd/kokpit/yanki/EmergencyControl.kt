package com.ocbstd.kokpit.yanki

import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.media.AudioManager
import android.os.BatteryManager
import android.os.PowerManager
import android.os.SystemClock
import java.util.Locale

/**
 * Emergency mode on this phone: connects [EmergencyCore] to sensors, location, sound, Bluetooth and
 * the conversations. Except for [view] and the settings, use it only on the mesh thread.
 */
class EmergencyControl(private val context: Context, private val yanki: Yanki) {
    private val prefs = context.getSharedPreferences("emergency", Context.MODE_PRIVATE)
    private val handler = yanki.handler
    private val sound = Sound(context)
    val locator = Locator(context, handler, prefs, yanki::log, ::located)
    private val motion = Motion(context, handler)
    private val vote = ShakeVote()
    private val wakeLock = (context.getSystemService(Context.POWER_SERVICE) as PowerManager)
        .newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "kokpit:acil").apply { setReferenceCounted(false) }

    /** The state for other threads. */
    class View(val state: EmergencyCore.State, val reason: String, val since: Long, val drill: Boolean) {
        val active get() = state != EmergencyCore.State.IDLE
    }

    @Volatile
    var view = View(EmergencyCore.State.IDLE, "", 0, false)
        private set

    private val core: EmergencyCore = EmergencyCore(
        System::currentTimeMillis,
        object : EmergencyCore.Actions {
            override fun ask(on: Boolean, reason: String) {
                if (on) {
                    askedAt = System.currentTimeMillis()
                    knocks = KnockDetector()
                    yanki.service?.showQuestion(reason, drill = isDrill())
                    sound.alarm(true)
                } else {
                    sound.alarm(false)
                    yanki.service?.hideQuestion()
                }
            }

            override fun beacon(on: Boolean) {
                signalling = on
                yanki.service?.signal()
            }

            override fun report(condition: Condition, people: Int, note: String) = send(condition, people, note)
            override fun changed() = publishView()
        },
    )

    /** Whether this phone advertises that its owner needs help. */
    var signalling = false
        private set
    private var askedAt = 0L
    private var knocks = KnockDetector()
    private var shakes = ShakeDetector()
    private var quakes = emptyList<Quake>()
    private var reported: Place? = null
    private var lastRing = 0L
    private var lastWhistle = 0L

    // ---- settings ----------------------------------------------------------------------------

    /** The user has set up emergency mode. Without it the phone never starts it by itself. */
    var ready: Boolean
        get() = prefs.getBoolean("ready", false)
        set(value) = prefs.edit().putBoolean("ready", value).apply()

    /** Others are told when the question stays unanswered. */
    var autoReport: Boolean
        get() = prefs.getBoolean("auto_report", false)
        set(value) = prefs.edit().putBoolean("auto_report", value).apply()

    /** Calls for help also go to strangers nearby, unencrypted. */
    var tellNearby: Boolean
        get() = prefs.getBoolean("tell_nearby", true)
        set(value) = prefs.edit().putBoolean("tell_nearby", value).apply()

    /** While passing a phone that calls for help, tells others where, without a name. */
    var mapping: Boolean
        get() = prefs.getBoolean("mapping", true)
        set(value) = prefs.edit().putBoolean("mapping", value).apply()

    /** Conversations that are not told. Everyone else is, also people added later. */
    var untold: Set<String>
        get() = prefs.getStringSet("untold", null)?.toSet().orEmpty()
        set(value) = prefs.edit().putStringSet("untold", value).apply()

    // ---- what the user does ------------------------------------------------------------------

    fun fine(people: Int, note: String) = act { core.fine(people, clipNote(note)) }

    fun help(people: Int, note: String) = act {
        ensureService()
        reported = null
        core.help(people, clipNote(note))
        if (!isDrill()) locator.seek()
    }

    fun dismiss() = act { core.dismiss() }

    fun drill() {
        ensureService()
        act { core.trigger("Tatbikat: gerçek bir deprem değil", autoReport = false, exercise = true) }
    }

    /** The whistle, also usable without an emergency. */
    fun whistle(on: Boolean) = sound.whistle(if (on) WHISTLE_BY_HAND_MS else 0)

    // ---- what happens around the phone -------------------------------------------------------

    /** News from the server's list of earthquakes. */
    fun quakes(list: List<Quake>) {
        quakes = list
        checkQuakes()
    }

    private fun checkQuakes() {
        if (!ready || quakes.isEmpty()) return
        val here = locator.last ?: return
        val now = System.currentTimeMillis()
        val seen = prefs.getStringSet("quakes_seen", null).orEmpty()
        val fresh = quakes.filter { it.id !in seen }
        if (fresh.isEmpty()) return
        prefs.edit().putStringSet("quakes_seen", quakes.map { it.id }.toSet()).apply()
        val near = fresh.filter {
            it.concerns(here) && now - it.at < QUAKE_AGE_MS && it.at > prefs.getLong("answered_at", 0)
        }.maxByOrNull { it.magnitude } ?: return
        val size = String.format(Locale.forLanguageTag("tr"), "%.1f", near.magnitude)
        trigger("$size büyüklüğünde deprem: ${near.place}")
    }

    /** A neighbour's phone shakes. */
    fun neighbourShook(node: String) = shook(node)

    private fun shook(node: String) {
        if (!ready) return
        val n = vote.add(node, System.currentTimeMillis())
        yanki.log("sarsıntı: ${if (node == OWN) "bu telefon" else MeshCore.short(node)}, toplam $n")
        if (n >= ShakeVote.SURE) {
            trigger("Yakındaki $n telefon aynı anda sarsıntı hissetti")
        } else if (n == 2 && !view.active) {
            yanki.service?.suggest()
        }
    }

    private fun trigger(why: String) {
        yanki.log("acil durum: $why")
        reported = null
        ensureService()
        act { core.trigger(why, autoReport) }
        if (view.active) locator.seek()
    }

    /** The radio hears a phone that calls for help. Only who has set up emergency mode was told about this. */
    fun heard(beacon: String, rssi: Int) {
        if (!ready || !mapping || signalling || !locator.allowed) return
        val now = System.currentTimeMillis()
        val s = sighter.hear(beacon, rssi, locator.current, now)
        if (s != null) {
            lastSighting = now
            yanki.log("yardım işareti duyuldu: ${MeshCore.short(beacon)}, $rssi dBm; yeri paylaşıldı")
            yanki.chats.sighted(s)
        }
        // Who walks on needs new positions; who stays near the phone doesn't, and GPS costs battery.
        val pause = if (now - lastSighting < WALKING_MS) 0 else STANDING_MS
        if (now - lastSearch > pause) {
            lastSearch = now
            locator.seek()
        }
    }

    private val sighter = Sighter()
    private var lastSighting = 0L
    private var lastSearch = 0L

    /** Someone started a roll call in a group. */
    fun asked(person: Person, group: Group, at: Long) {
        val now = System.currentTimeMillis()
        if (now - at > ASKED_AGE_MS || now - (lastAsked[group.id] ?: 0) < ASKED_EVERY_MS || view.active) return
        lastAsked[group.id] = now
        yanki.service?.notifyRollCall(person, group)
    }

    private val lastAsked = HashMap<String, Long>()

    /** Someone who searches asks for a sound. Only a phone that signals for help obeys. */
    fun ring() {
        val now = System.currentTimeMillis()
        if (!signalling || now - lastRing < RING_EVERY_MS) return
        lastRing = now
        yanki.log("arayan biri düdük istedi")
        hold(RING_MS)
        sound.whistle(RING_MS)
    }

    private fun located(place: Place) {
        checkQuakes()
        if (!signalling) return
        // A first or clearly better position is worth another report before the usual time.
        val old = reported
        if (old == null || place.accuracyM * 3 < old.accuracyM ||
            place.distanceKm(old.latitude, old.longitude) * 1000 > 3 * (place.accuracyM + old.accuracyM)
        ) {
            act { core.improved() }
        }
    }

    // ---- running -----------------------------------------------------------------------------

    /** After a restart of the app in the middle of an emergency. */
    fun restore() {
        prefs.getString("state", null)?.takeIf { it.isNotEmpty() }?.let { saved -> act { core.restore(saved) } }
    }

    /** From the service, every few seconds and from its alarm. */
    fun tick() {
        if (view.active) act { core.tick() }
        when (view.state) {
            EmergencyCore.State.ASKING -> hold(ASK_HOLD_MS)
            EmergencyCore.State.SILENT -> {
                val now = System.currentTimeMillis()
                if (now - lastWhistle > WHISTLE_EVERY_MS && (battery() ?: 100) > LOW_BATTERY) {
                    lastWhistle = now
                    hold(RING_MS)
                    sound.whistle(RING_MS)
                }
            }
            else -> Unit
        }
        if (yanki.service != null) locator.refresh(signalling && !lowBattery)
        listen()
        // Normally the service calls this; without Bluetooth permission there is none.
        if (yanki.service == null && view.active) {
            handler.removeCallbacks(aloneTick)
            handler.postDelayed(aloneTick, ALONE_TICK_MS)
        }
    }

    private val aloneTick = Runnable(::tick)

    val lowBattery get() = (battery() ?: 100) <= LOW_BATTERY

    /** Sensors need an awake phone, so they run only when it is worth it. */
    private fun listen() {
        val state = view.state
        val running = yanki.service != null
        when {
            running && (state == EmergencyCore.State.ASKING || state == EmergencyCore.State.SILENT) &&
                (battery() ?: 100) > KNOCK_BATTERY -> listen(fast = true) { t, x, y, z ->
                hold(SENSOR_HOLD_MS)
                // Our own vibration would look like knocking.
                if (!sound.vibrating && knocks.feed(t, x, y, z)) act { core.knock() }
            }
            running && ready && state == EmergencyCore.State.IDLE && plugged() -> listen(fast = false) { t, x, y, z ->
                hold(SENSOR_HOLD_MS)
                if (shakes.feed(t, x, y, z) && !phoneRings()) {
                    yanki.mesh.shaking()
                    shook(OWN)
                }
            }
            else -> {
                motion.stop()
                shakes = ShakeDetector()
            }
        }
    }

    private fun listen(fast: Boolean, feed: (Long, Double, Double, Double) -> Unit) {
        hold(SENSOR_HOLD_MS) // until the first reading
        motion.start(fast, feed)
    }

    fun serviceStopped() {
        motion.stop()
        sound.alarm(false)
        if (wakeLock.isHeld) wakeLock.release()
        heldUntil = 0
    }

    private fun act(block: () -> Unit) {
        val before = view.state
        val wasDrill = view.drill
        block()
        prefs.edit().putString("state", if (view.active && !view.drill) core.save() else "")
            .putString("node", if (view.active && !view.drill) yanki.mesh.nodeId else "").apply()
        if (before != view.state && before != EmergencyCore.State.IDLE && !view.active) {
            if (!wasDrill) prefs.edit().putLong("answered_at", System.currentTimeMillis()).apply()
            locator.stop()
        }
        if (before != view.state) {
            hold(ASK_HOLD_MS)
            yanki.service?.emergencyChanged() ?: handler.post(aloneTick)
        }
    }

    private fun isDrill(): Boolean = core.drill

    private fun publishView() {
        view = View(core.state, core.reason, core.since, core.drill)
        yanki.changed(Yanki.EMERGENCY)
    }

    /** Keeps the phone awake for at least this long. Cheap enough for every sensor reading. */
    private fun hold(ms: Long) {
        val until = SystemClock.elapsedRealtime() + ms
        if (until - heldUntil < 3_000) return
        heldUntil = until
        wakeLock.acquire(ms)
    }

    private var heldUntil = 0L

    /** A call for help is useless while the radio is off. */
    private fun ensureService() {
        if (yanki.service != null || YankiService.missingPermissions(context).isNotEmpty()) return
        yanki.enabled = YankiService.start(context) || yanki.enabled
    }

    private fun send(condition: Condition, people: Int, note: String) {
        val place = locator.last?.takeIf { System.currentTimeMillis() - it.at < PLACE_AGE_MS }
        reported = place
        val status = Status(condition, battery(), people, place, yanki.mesh.nodeId, yanki.name.ifEmpty { "İsimsiz" }, note)
        // Strangers who heard the call for help must also hear that it is over.
        val nearby = if (condition == Condition.OK) prefs.getBoolean("nearby_told", false) else tellNearby
        prefs.edit().putBoolean("nearby_told", nearby && condition != Condition.OK).apply()
        yanki.report(status, untold, nearby)
        yanki.log("durum bildirildi: $condition, konum ${if (place == null) "yok" else "±${place.accuracyM} m"}")
    }

    fun battery(): Int? =
        (context.getSystemService(Context.BATTERY_SERVICE) as BatteryManager)
            .getIntProperty(BatteryManager.BATTERY_PROPERTY_CAPACITY).takeIf { it in 0..100 }

    private fun plugged(): Boolean =
        (context.registerReceiver(null, IntentFilter(Intent.ACTION_BATTERY_CHANGED))
            ?.getIntExtra(BatteryManager.EXTRA_PLUGGED, 0) ?: 0) != 0

    /** The vibration of a ringing phone must not count as an earthquake. */
    private fun phoneRings() =
        (context.getSystemService(Context.AUDIO_SERVICE) as AudioManager).mode == AudioManager.MODE_RINGTONE

    private fun clipNote(text: String): String {
        var t = text.trim()
        while (t.toByteArray().size > Content.MAX_NOTE) t = t.dropLast(1)
        return t
    }

    companion object {
        private const val OWN = "bu"
        private const val QUAKE_AGE_MS = 2 * 60 * 60_000L
        private const val PLACE_AGE_MS = 12 * 60 * 60_000L
        private const val ASK_HOLD_MS = 60_000L
        private const val SENSOR_HOLD_MS = 10_000L
        private const val ALONE_TICK_MS = 5_000L
        private const val WALKING_MS = 3 * 60_000L
        private const val STANDING_MS = 15 * 60_000L
        private const val ASKED_AGE_MS = 6 * 60 * 60_000L
        private const val ASKED_EVERY_MS = 10 * 60_000L
        private const val RING_EVERY_MS = 20_000L
        private const val RING_MS = 10_000L
        private const val WHISTLE_BY_HAND_MS = 60_000L
        private const val WHISTLE_EVERY_MS = 10 * 60_000L

        /** Percent. Below this the phone only signals, and more rarely. */
        private const val LOW_BATTERY = 15
        private const val KNOCK_BATTERY = 30

        /** Searchers match the signal by this id, so it must survive a restart during an emergency. */
        fun savedNode(context: Context): String? =
            context.getSharedPreferences("emergency", Context.MODE_PRIVATE).getString("node", null)
                ?.takeIf { it.length == Yanki.NODE_ID * 2 }
    }
}
