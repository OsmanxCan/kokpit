package com.ocbstd.kokpit.yanki

import android.Manifest
import android.annotation.SuppressLint
import android.content.Context
import android.content.SharedPreferences
import android.content.pm.PackageManager
import android.hardware.Sensor
import android.hardware.SensorEvent
import android.hardware.SensorEventListener
import android.hardware.SensorManager
import android.location.Location
import android.location.LocationListener
import android.location.LocationManager
import android.media.AudioAttributes
import android.media.AudioFormat
import android.media.AudioManager
import android.media.AudioTrack
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.SystemClock
import android.os.VibrationEffect
import android.os.Vibrator
import kotlin.math.PI
import kotlin.math.roundToInt
import kotlin.math.sin

/** Accelerometer readings on [handler]'s thread. */
class Motion(context: Context, private val handler: Handler) {
    private val manager = context.getSystemService(Context.SENSOR_SERVICE) as SensorManager
    private var listener: SensorEventListener? = null
    private var fast = false

    /** Does nothing when already running at this speed. [fast]: 100 readings per second instead of 50. */
    fun start(fast: Boolean, feed: (Long, Double, Double, Double) -> Unit) {
        if (listener != null && this.fast == fast) return
        stop()
        val sensor = manager.getDefaultSensor(Sensor.TYPE_ACCELEROMETER) ?: return
        val l = object : SensorEventListener {
            override fun onSensorChanged(e: SensorEvent) =
                feed(e.timestamp / 1_000_000, e.values[0].toDouble(), e.values[1].toDouble(), e.values[2].toDouble())

            override fun onAccuracyChanged(sensor: Sensor?, accuracy: Int) = Unit
        }
        if (manager.registerListener(l, sensor, if (fast) 10_000 else 20_000, handler)) {
            listener = l
            this.fast = fast
        }
    }

    fun stop() {
        listener?.let(manager::unregisterListener)
        listener = null
    }
}

/** The position of this phone, from Android itself; Google services are not needed. */
@SuppressLint("MissingPermission") // checked in [allowed]
class Locator(
    private val context: Context,
    private val handler: Handler,
    private val prefs: SharedPreferences,
    private val log: (String) -> Unit,
    private val found: (Place) -> Unit,
) {
    private val manager = context.getSystemService(Context.LOCATION_SERVICE) as LocationManager
    private var seeking = false
    private var lastSeek = 0L
    private var lastLook = 0L

    /** Kept over restarts: in the background Android may not tell us the current one. */
    @Volatile
    var last: Place? = prefs.getString("place", null)?.split(",")?.let { p ->
        try {
            Place(p[0].toDouble(), p[1].toDouble(), p[2].toInt(), p[3].toLong())
        } catch (_: RuntimeException) {
            null
        }
    }
        private set

    val allowed get() = allowed(context)

    /** The newest reading of this run, also a rough one. For someone who walks, [last] may be behind. */
    var current: Place? = null
        private set

    /** Takes what other apps already found out; costs no power. [insist]: also measure now and then. */
    fun refresh(insist: Boolean) {
        val now = SystemClock.elapsedRealtime()
        if (insist && now - lastSeek > SEEK_EVERY_MS) seek()
        if (!allowed || lastLook != 0L && now - lastLook < LOOK_EVERY_MS) return
        lastLook = now
        for (p in providers()) {
            try {
                manager.getLastKnownLocation(p)?.let(::take)
            } catch (e: RuntimeException) {
                log("konum okunamadı ($p): ${e.message}")
            }
        }
    }

    /** Measures for up to two minutes. */
    fun seek() {
        lastLook = 0
        if (seeking || !allowed) return
        lastSeek = SystemClock.elapsedRealtime()
        seeking = true
        for (p in providers()) {
            try {
                manager.requestLocationUpdates(p, 0L, 0f, listener, handler.looper)
            } catch (e: RuntimeException) {
                log("konum istenemedi ($p): ${e.message}")
            }
        }
        handler.postDelayed(::stop, SEEK_MS)
    }

    fun stop() {
        if (!seeking) return
        seeking = false
        try {
            manager.removeUpdates(listener)
        } catch (e: RuntimeException) {
            log("konum durdurulamadı: ${e.message}")
        }
    }

    private fun providers() = manager.getProviders(true)

    // All methods are needed: before Android 11 the missing ones crash the app.
    private val listener = object : LocationListener {
        override fun onLocationChanged(location: Location) {
            take(location)
            if (seeking && location.hasAccuracy() && location.accuracy <= GOOD_M) stop()
        }

        override fun onProviderEnabled(provider: String) = Unit
        override fun onProviderDisabled(provider: String) = Unit

        @Deprecated("Deprecated in Java")
        override fun onStatusChanged(provider: String?, status: Int, extras: Bundle?) = Unit
    }

    private fun take(l: Location) {
        val accuracy = if (l.hasAccuracy()) l.accuracy.roundToInt().coerceIn(1, 60_000) else 1000
        if (l.time > (current?.at ?: 0)) {
            current = try {
                Place(l.latitude, l.longitude, accuracy, l.time)
            } catch (_: IllegalArgumentException) {
                return
            }
        }
        val old = last
        // A rough new position does not replace a good one from a moment ago.
        if (old != null && (l.time <= old.at || accuracy > old.accuracyM && l.time - old.at < FRESH_MS)) return
        val place = try {
            Place(l.latitude, l.longitude, accuracy, l.time)
        } catch (_: IllegalArgumentException) {
            return
        }
        last = place
        prefs.edit().putString("place", "${place.latitude},${place.longitude},$accuracy,${place.at}").apply()
        found(place)
    }

    companion object {
        private const val SEEK_MS = 2 * 60_000L
        private const val SEEK_EVERY_MS = 30 * 60_000L
        private const val LOOK_EVERY_MS = 10 * 60_000L
        private const val FRESH_MS = 2 * 60_000L
        private const val GOOD_M = 15f

        fun allowed(context: Context) =
            context.checkSelfPermission(Manifest.permission.ACCESS_COARSE_LOCATION) == PackageManager.PERMISSION_GRANTED ||
                context.checkSelfPermission(Manifest.permission.ACCESS_FINE_LOCATION) == PackageManager.PERMISSION_GRANTED
    }
}

/** The loud question and the whistle. They use the alarm volume, so silent mode does not hide them. */
class Sound(context: Context) {
    private val audio = context.getSystemService(Context.AUDIO_SERVICE) as AudioManager

    @Suppress("DEPRECATION")
    private val vibrator = context.getSystemService(Context.VIBRATOR_SERVICE) as Vibrator
    private val attributes = AudioAttributes.Builder().setUsage(AudioAttributes.USAGE_ALARM)
        .setContentType(AudioAttributes.CONTENT_TYPE_SONIFICATION).build()
    private var player: Thread? = null

    @Volatile
    private var until = 0L

    /** The volume before we raised it. */
    private var volume = -1
    private var vibratesUntil = 0L
    val vibrating get() = SystemClock.elapsedRealtime() < vibratesUntil

    fun alarm(on: Boolean) {
        if (!on) {
            vibrator.cancel()
            vibratesUntil = 0
            stop()
            return
        }
        vibratesUntil = SystemClock.elapsedRealtime() + VIBRATE_MS
        vibrate()
        play(EmergencyCore.ANSWER_MS + 10_000) { at ->
            // Loud at first; later with pauses, so that knocking can be recognised.
            val s = at / 1000
            if (s < VIBRATE_MS / 1000 || s % 15 < 4) (if ((at / 400) % 2 == 0L) 900.0 else 1300.0) else 0.0
        }
    }

    /** Short blasts at 3 kHz: easy to hear and to locate, and small speakers are loud there. 0 stops it. */
    fun whistle(ms: Long) {
        if (ms == 0L) stop() else play(ms) { at -> if (at % 1500 < 900) (if ((at / 60) % 2 == 0L) 2900.0 else 3200.0) else 0.0 }
    }

    private fun vibrate() {
        val pattern = LongArray((VIBRATE_MS / 1000).toInt() * 2) { if (it == 0) 0 else if (it % 2 == 1) 700 else 300 }
        try {
            if (Build.VERSION.SDK_INT >= 26) {
                @Suppress("DEPRECATION")
                vibrator.vibrate(VibrationEffect.createWaveform(pattern, -1), attributes)
            } else {
                @Suppress("DEPRECATION")
                vibrator.vibrate(pattern, -1, attributes)
            }
        } catch (_: RuntimeException) {
            vibratesUntil = 0
        }
    }

    /** [tone] gives the frequency for each moment (ms), 0 for silence. */
    private fun play(ms: Long, tone: (Long) -> Double) {
        stop()
        raiseVolume()
        val end = SystemClock.elapsedRealtime() + ms
        until = end
        player = Thread({
            try {
                stream(tone) { until == end && SystemClock.elapsedRealtime() < end }
            } catch (_: RuntimeException) {
                // Another app holds the audio device; the vibration and the screen remain.
            }
            if (until == end) restoreVolume()
        }, "yanki-sound").also { it.start() }
    }

    private fun stop() {
        until = 0
        player?.join(500)
        player = null
        restoreVolume()
    }

    private fun stream(tone: (Long) -> Double, wanted: () -> Boolean) {
        val format = AudioFormat.Builder().setEncoding(AudioFormat.ENCODING_PCM_16BIT).setSampleRate(RATE)
            .setChannelMask(AudioFormat.CHANNEL_OUT_MONO).build()
        val size = AudioTrack.getMinBufferSize(RATE, AudioFormat.CHANNEL_OUT_MONO, AudioFormat.ENCODING_PCM_16BIT)
            .coerceAtLeast(RATE / 5)
        val track = AudioTrack(attributes, format, size, AudioTrack.MODE_STREAM, AudioManager.AUDIO_SESSION_ID_GENERATE)
        try {
            track.play()
            val chunk = ShortArray(RATE / 20)
            var n = 0L
            var phase = 0.0
            var level = 0.0
            while (wanted()) {
                for (i in chunk.indices) {
                    val f = tone(n * 1000 / RATE)
                    // Soft edges instead of clicks.
                    level += ((if (f > 0) 1.0 else 0.0) - level) * 0.01
                    phase += 2 * PI * (if (f > 0) f else 1000.0) / RATE
                    if (phase > 2 * PI) phase -= 2 * PI
                    chunk[i] = (sin(phase) * level * 32000).toInt().toShort()
                    n++
                }
                if (track.write(chunk, 0, chunk.size) < 0) return
            }
        } finally {
            track.release()
        }
    }

    @Synchronized
    private fun raiseVolume() {
        try {
            if (volume < 0) volume = audio.getStreamVolume(AudioManager.STREAM_ALARM)
            audio.setStreamVolume(AudioManager.STREAM_ALARM, audio.getStreamMaxVolume(AudioManager.STREAM_ALARM), 0)
        } catch (_: SecurityException) {
            volume = -1 // "do not disturb" forbids it
        }
    }

    @Synchronized
    private fun restoreVolume() {
        if (volume < 0) return
        try {
            audio.setStreamVolume(AudioManager.STREAM_ALARM, volume, 0)
        } catch (_: SecurityException) {
            // stays loud
        }
        volume = -1
    }

    private companion object {
        const val RATE = 44_100
        const val VIBRATE_MS = 20_000L
    }
}
