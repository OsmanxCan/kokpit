package com.ocbstd.kokpit.yanki

import android.Manifest
import android.app.AlarmManager
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.bluetooth.BluetoothAdapter
import android.bluetooth.BluetoothManager
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.content.pm.PackageManager
import android.content.pm.ServiceInfo
import android.graphics.drawable.Icon
import android.media.AudioAttributes
import android.media.RingtoneManager
import android.os.Build
import android.os.Handler
import android.os.IBinder
import android.os.PowerManager
import android.os.SystemClock
import com.ocbstd.kokpit.MainActivity
import com.ocbstd.kokpit.R

/**
 * Keeps the mesh running while the app is closed or the screen is off. Runs without Flutter: the
 * screens only show what this service stores.
 */
class YankiService : Service() {
    private lateinit var yanki: Yanki
    private lateinit var handler: Handler
    private lateinit var wakeLock: PowerManager.WakeLock
    private var transport: BleTransport? = null

    /** Snapshot for the screens, which run on another thread. */
    class Snapshot(
        val bluetoothOn: Boolean,
        val advertising: Boolean,
        val scanning: Boolean,
        val connected: List<String>,
        val nearby: List<NearbyPhone>,
    )

    @Volatile
    var snapshot = Snapshot(false, false, false, emptyList(), emptyList())
        private set

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onCreate() {
        super.onCreate()
        yanki = Yanki.get(this)
        handler = yanki.handler
        wakeLock = (getSystemService(Context.POWER_SERVICE) as PowerManager)
            .newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "kokpit:yanki")
            .apply { setReferenceCounted(false) }
        val filter = IntentFilter(BluetoothAdapter.ACTION_STATE_CHANGED)
        if (Build.VERSION.SDK_INT >= 33) {
            registerReceiver(bluetoothState, filter, Context.RECEIVER_EXPORTED)
        } else {
            registerReceiver(bluetoothState, filter)
        }
        yanki.service = this
        yanki.link?.kick()
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (!goForeground()) {
            stopSelf()
            return START_NOT_STICKY
        }
        handler.post {
            startRadio()
            signal()
            if (yanki.emergency.view.state == EmergencyCore.State.ASKING) yanki.emergency.view.let { showQuestion(it.reason, it.drill) }
            handler.removeCallbacks(ticker)
            ticker.run()
        }
        scheduleAlarm()
        yanki.changed(Yanki.STATUS)
        return START_STICKY
    }

    override fun onDestroy() {
        yanki.service = null
        unregisterReceiver(bluetoothState)
        alarmManager().cancel(alarmIntent())
        handler.post {
            handler.removeCallbacks(ticker)
            yanki.emergency.serviceStopped()
            stopRadio()
            if (wakeLock.isHeld) wakeLock.release()
        }
        yanki.changed(Yanki.STATUS)
        super.onDestroy()
    }

    /** From the alarm: timers don't run while the phone sleeps. */
    fun wake() {
        handler.post {
            onActivity()
            yanki.trim()
            yanki.link?.kick()
            yanki.emergency.tick()
            if (transport == null) startRadio() else transport?.tick()
        }
        scheduleAlarm()
    }

    private val ticker = object : Runnable {
        override fun run() {
            yanki.emergency.tick()
            if (yanki.emergency.signalling) signal()
            val asking = yanki.emergency.view.state == EmergencyCore.State.ASKING
            handler.postDelayed(this, if (asking) 3_000L else 30_000L)
        }
    }

    /** The emergency state changed: look again now and count the new time. */
    fun emergencyChanged() {
        handler.removeCallbacks(ticker)
        handler.post(ticker)
        refresh()
    }

    /** Advertises whether this phone needs help. */
    fun signal() {
        val e = yanki.emergency
        // In steps of ten, so that advertising isn't restarted all the time.
        transport?.signal(e.signalling, e.battery()?.let { (it + 5) / 10 * 10 }, e.lowBattery)
    }

    /** Signal strengths of the phones around, for a searcher. Listens harder while this is called. */
    fun signals(): List<NearbyPhone> {
        transport?.finder()
        return transport?.nearby.orEmpty()
    }

    private fun startRadio() {
        if (transport != null) return
        val adapter = (getSystemService(Context.BLUETOOTH_SERVICE) as BluetoothManager).adapter
        if (adapter?.isEnabled != true || missingPermissions(this).isNotEmpty()) {
            yanki.log("bekliyor: Bluetooth kapalı veya izin yok")
            refresh()
            return
        }
        val mesh = yanki.mesh
        val t = BleTransport(this, handler, mesh.nodeId, object : BleTransport.Events {
            override fun opened(link: Link) = mesh.opened(link)
            override fun received(linkId: String, bytes: ByteArray) = mesh.received(linkId, bytes)
            override fun closed(linkId: String) = mesh.closed(linkId)
            override fun isConnectedTo(node: String) = mesh.isConnectedTo(node)
            override fun onNearbyChanged() = refresh()
            override fun onHelp(node: String, rssi: Int) = yanki.emergency.heard(node, rssi)
            override fun onActivity() = this@YankiService.onActivity()
            override fun log(text: String) = yanki.log(text)
        })
        transport = t
        yanki.log("başladı, bu telefon: ${MeshCore.short(mesh.nodeId)}")
        signal()
        t.start()
        refresh()
    }

    private fun stopRadio() {
        transport?.stop()
        transport = null
        refresh()
    }

    private fun onActivity() {
        wakeLock.acquire(WAKE_MS)
    }

    /** Must be called on the mesh thread. */
    fun refresh() {
        val t = transport
        snapshot = Snapshot(
            bluetoothOn = t != null,
            advertising = t?.advertising ?: false,
            scanning = t?.scanning ?: false,
            connected = if (t != null) yanki.mesh.connectedNodes else emptyList(),
            nearby = t?.nearby.orEmpty(),
        )
        yanki.changed(Yanki.STATUS)
        // After onDestroy a notify() would leave a notification nobody removes.
        if (yanki.service === this) notificationManager().notify(NOTIFICATION_ONGOING, ongoing())
    }

    private val bluetoothState = object : BroadcastReceiver() {
        override fun onReceive(context: Context, intent: Intent) {
            when (intent.getIntExtra(BluetoothAdapter.EXTRA_STATE, BluetoothAdapter.ERROR)) {
                BluetoothAdapter.STATE_ON -> handler.post { startRadio() }
                BluetoothAdapter.STATE_TURNING_OFF, BluetoothAdapter.STATE_OFF -> handler.post {
                    if (transport != null) yanki.log("Bluetooth kapandı")
                    stopRadio()
                }
            }
        }
    }

    // ---- notifications -----------------------------------------------------------------------

    private fun goForeground(): Boolean {
        createChannels()
        // Android allows the location type only from an open app; opening the app calls this again.
        if (Locator.allowed(this) && goForeground(location = true)) return true
        return goForeground(location = false)
    }

    private fun goForeground(location: Boolean): Boolean = try {
        if (Build.VERSION.SDK_INT >= 29) {
            // Before Android 12, Bluetooth scanning counts as location use.
            val type = ServiceInfo.FOREGROUND_SERVICE_TYPE_CONNECTED_DEVICE or
                (if (location || Build.VERSION.SDK_INT < 31) ServiceInfo.FOREGROUND_SERVICE_TYPE_LOCATION else 0)
            startForeground(NOTIFICATION_ONGOING, ongoing(), type)
        } else {
            startForeground(NOTIFICATION_ONGOING, ongoing())
        }
        true
    } catch (e: RuntimeException) { // missing permission or a start Android does not allow
        if (!location) yanki.log("arka plan servisi başlatılamadı: ${e.message}")
        false
    }

    private fun createChannels() {
        if (Build.VERSION.SDK_INT < 26) return
        notificationManager().createNotificationChannels(
            listOf(
                NotificationChannel(CHANNEL_ONGOING, "Yankı açık", NotificationManager.IMPORTANCE_LOW).apply {
                    description = "Yankı arka planda çalışırken görünür"
                    setShowBadge(false)
                },
                NotificationChannel(CHANNEL_MESSAGES, "Yankı mesajları", NotificationManager.IMPORTANCE_HIGH),
                NotificationChannel(CHANNEL_OPEN, "Yankı açık oda", NotificationManager.IMPORTANCE_DEFAULT),
                NotificationChannel(CHANNEL_NOTICES, "Kokpit bildirimleri", NotificationManager.IMPORTANCE_DEFAULT).apply {
                    description = "Görevler, paylaşımlar ve sunucu bilgileri"
                },
                NotificationChannel(CHANNEL_ALERTS, "Önemli sunucu uyarıları", NotificationManager.IMPORTANCE_HIGH),
                NotificationChannel(CHANNEL_QUESTION, "İyi misin?", NotificationManager.IMPORTANCE_HIGH).apply {
                    description = "Deprem sonrası soru. Sesini uygulama kendisi çalar"
                    setSound(null, null)
                    enableVibration(false)
                    lockscreenVisibility = Notification.VISIBILITY_PUBLIC
                },
                NotificationChannel(CHANNEL_HELP, "Yardım isteyenler", NotificationManager.IMPORTANCE_HIGH).apply {
                    description = "Biri yardım istediğinde"
                    setSound(
                        RingtoneManager.getDefaultUri(RingtoneManager.TYPE_ALARM),
                        AudioAttributes.Builder().setUsage(AudioAttributes.USAGE_ALARM).build(),
                    )
                    enableVibration(true)
                },
            ),
        )
    }

    private fun openApp(emergency: Boolean): PendingIntent = PendingIntent.getActivity(
        this, if (emergency) 2 else 0,
        Intent(this, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP)
            .putExtra(MainActivity.SHOW_EMERGENCY, emergency),
        PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
    )

    private fun builder(channel: String, emergency: Boolean = false): Notification.Builder {
        val b = if (Build.VERSION.SDK_INT >= 26) {
            Notification.Builder(this, channel)
        } else {
            @Suppress("DEPRECATION")
            Notification.Builder(this)
        }
        return b.setSmallIcon(R.drawable.ic_yanki).setContentIntent(openApp(emergency))
    }

    private fun ongoing(): Notification {
        val n = snapshot.connected.size
        val text = when {
            !snapshot.bluetoothOn -> "Bluetooth kapalı"
            n == 0 -> "Yakında telefon aranıyor"
            else -> "$n telefonla bağlı"
        }
        val e = yanki.emergency.view
        val title = when {
            !e.active || e.drill -> "Yankı açık"
            e.state == EmergencyCore.State.ASKING -> "İyi misin?"
            else -> "Yardım işareti gönderiliyor"
        }
        return builder(CHANNEL_ONGOING).setContentTitle(title).setContentText(text)
            .setOngoing(true).setOnlyAlertOnce(true).build()
    }

    fun notifyMessage(message: ChatMessage) {
        val person = yanki.db.person(message.senderId)?.shownName ?: message.senderName
        val title = when {
            message.chat == ChatCore.OPEN_ROOM -> "$person (açık oda)"
            message.chat.startsWith(ServerChat.CHAT) -> {
                val chat = yanki.db.serverChats().firstOrNull { it.chat == message.chat }
                if (chat == null || chat.direct) message.senderName else "${message.senderName}, ${chat.title}"
            }
            message.chat.startsWith("g:") -> "$person, ${yanki.db.group(message.chat.drop(2))?.title.orEmpty()}"
            else -> person
        }
        show(if (message.chat == ChatCore.OPEN_ROOM) CHANNEL_OPEN else CHANNEL_MESSAGES, message.chat, title, message.body)
    }

    /** How someone is, after an earthquake. The same news from the same person rings only once. */
    fun notifyStatus(person: Person, status: Status) {
        val now = System.currentTimeMillis()
        val old = told[person.id]
        if (old != null && old.first == status.condition && now - old.second < TELL_AGAIN_MS) return
        told[person.id] = status.condition to now
        val name = if (person.trust == Trust.CONTACT) person.shownName else "${person.name} (yakındaki biri)"
        val title = when (status.condition) {
            Condition.OK -> "$name iyi"
            Condition.HELP -> "$name yardım istiyor"
            Condition.NO_ANSWER -> "$name cevap vermiyor"
        }
        val text = listOf(status.note, if (status.people > 1) "${status.people} kişi" else "", "Ayrıntı ve konum için dokun")
            .filter { it.isNotEmpty() }.joinToString(". ")
        val channel = if (status.condition == Condition.OK) CHANNEL_MESSAGES else CHANNEL_HELP
        val n = builder(channel, emergency = true).setContentTitle(title).setContentText(text).setAutoCancel(true)
        @Suppress("DEPRECATION") // for phones before notification channels
        if (Build.VERSION.SDK_INT < 26 && status.condition != Condition.OK) n.setPriority(Notification.PRIORITY_MAX).setDefaults(Notification.DEFAULT_ALL)
        notificationManager().notify(person.id, NOTIFICATION_STATUS, n.build())
    }

    private val told = HashMap<String, Pair<Condition, Long>>()

    /** A neighbour or relative asks the whole group. Can be answered from the notification. */
    fun notifyRollCall(person: Person, group: Group) {
        val n = builder(CHANNEL_HELP, emergency = true).setContentTitle("${group.title}: iyi misin?")
            .setContentText("${person.shownName} yoklama başlattı").setAutoCancel(true)
            .addAction(answer("İyiyim", AnswerReceiver.FINE_NOW, 6)).addAction(answer("Yardım lazım", AnswerReceiver.HELP_NOW, 7))
        @Suppress("DEPRECATION")
        if (Build.VERSION.SDK_INT < 26) n.setPriority(Notification.PRIORITY_MAX).setDefaults(Notification.DEFAULT_ALL)
        notificationManager().notify(NOTIFICATION_ROLL_CALL, n.build())
    }

    /** "Are you all right?", over the lock screen. */
    fun showQuestion(reason: String, drill: Boolean) {
        val open = openApp(emergency = true)
        val n = builder(CHANNEL_QUESTION, emergency = true)
            .setContentTitle(if (drill) "İyi misin? (tatbikat)" else "İyi misin?").setContentText(reason)
            .setCategory(Notification.CATEGORY_ALARM).setVisibility(Notification.VISIBILITY_PUBLIC)
            .setOngoing(true).setFullScreenIntent(open, true)
            .addAction(answer("İyiyim", AnswerReceiver.FINE, 3)).addAction(answer("Yardım lazım", AnswerReceiver.HELP, 4))
        @Suppress("DEPRECATION")
        if (Build.VERSION.SDK_INT < 26) n.setPriority(Notification.PRIORITY_MAX)
        notificationManager().notify(NOTIFICATION_QUESTION, n.build())
    }

    fun hideQuestion() = notificationManager().cancel(NOTIFICATION_QUESTION)

    /** Two phones shook: not enough for the alarm, but worth a quiet word. */
    fun suggest() {
        val n = builder(CHANNEL_OPEN, emergency = true).setContentTitle("Deprem mi oldu?")
            .setContentText("Yakındaki iki telefon sarsıntı hissetti. Yakınlarına haber vermek için dokun.")
            .setAutoCancel(true).build()
        notificationManager().notify(NOTIFICATION_SUGGEST, n)
    }

    private fun answer(text: String, action: String, code: Int): Notification.Action {
        val intent = PendingIntent.getBroadcast(
            this, code, Intent(this, AnswerReceiver::class.java).setAction(action),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
        )
        return Notification.Action.Builder(Icon.createWithResource(this, R.drawable.ic_yanki), text, intent).build()
    }

    /** One per page of the panel; a newer one replaces it. */
    fun notifyNotice(n: Notice) {
        val open = PendingIntent.getActivity(
            this, 5,
            // The action tells the intents apart.
            Intent(this, MainActivity::class.java).setAction("notice:${n.link}").addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP)
                .putExtra(MainActivity.OPEN_LINK, n.link),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
        )
        val text = builder(if (n.urgent) CHANNEL_ALERTS else CHANNEL_NOTICES).setContentTitle(n.title).setContentText(n.body)
            .setStyle(Notification.BigTextStyle().bigText(n.body)).setContentIntent(open).setAutoCancel(true).build()
        notificationManager().notify("${n.tag}:${n.link}", NOTIFICATION_NOTICE, text)
    }

    fun notifyRequest(person: Person) =
        show(CHANNEL_MESSAGES, "u:${person.id}", person.shownName, "Seninle konuşmak istiyor")

    /** One notification per conversation; a new message replaces the previous one. */
    private fun show(channel: String, chat: String, title: String, text: String) {
        val n = builder(channel).setContentTitle(title).setContentText(text)
            .setStyle(Notification.BigTextStyle().bigText(text)).setAutoCancel(true).build()
        notificationManager().notify(chat, NOTIFICATION_MESSAGE, n)
    }

    fun clearNotification(chat: String) = notificationManager().cancel(chat, NOTIFICATION_MESSAGE)

    private fun notificationManager() = getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager

    // ---- alarm -------------------------------------------------------------------------------

    private fun alarmManager() = getSystemService(Context.ALARM_SERVICE) as AlarmManager

    private fun alarmIntent(): PendingIntent = PendingIntent.getBroadcast(
        this, 1, Intent(this, WakeReceiver::class.java),
        PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
    )

    private fun scheduleAlarm() {
        alarmManager().setAndAllowWhileIdle(
            AlarmManager.ELAPSED_REALTIME_WAKEUP, SystemClock.elapsedRealtime() + ALARM_MS, alarmIntent(),
        )
    }

    companion object {
        private const val CHANNEL_ONGOING = "yanki_ongoing"
        private const val CHANNEL_MESSAGES = "yanki_messages"
        private const val CHANNEL_OPEN = "yanki_open"
        private const val NOTIFICATION_ONGOING = 1
        private const val NOTIFICATION_MESSAGE = 2
        private const val CHANNEL_QUESTION = "acil_soru"
        private const val CHANNEL_HELP = "acil_yardim"
        private const val CHANNEL_NOTICES = "kokpit_bildirim"
        private const val CHANNEL_ALERTS = "kokpit_uyari"
        private const val NOTIFICATION_NOTICE = 6
        const val NOTIFICATION_ROLL_CALL = 7
        private const val NOTIFICATION_QUESTION = 3
        private const val NOTIFICATION_STATUS = 4
        private const val NOTIFICATION_SUGGEST = 5
        private const val TELL_AGAIN_MS = 6 * 60 * 60_000L
        private const val WAKE_MS = 15_000L
        private const val ALARM_MS = 10 * 60_000L

        fun missingPermissions(context: Context): List<String> {
            val wanted = if (Build.VERSION.SDK_INT >= 31) {
                listOf(
                    Manifest.permission.BLUETOOTH_SCAN,
                    Manifest.permission.BLUETOOTH_ADVERTISE,
                    Manifest.permission.BLUETOOTH_CONNECT,
                )
            } else {
                listOf(Manifest.permission.ACCESS_FINE_LOCATION)
            }
            return wanted.filter { context.checkSelfPermission(it) != PackageManager.PERMISSION_GRANTED }
        }

        /** Returns false when Android does not allow starting right now. */
        fun start(context: Context): Boolean = try {
            val intent = Intent(context, YankiService::class.java)
            if (Build.VERSION.SDK_INT >= 26) context.startForegroundService(intent) else context.startService(intent)
            true
        } catch (e: RuntimeException) {
            Yanki.get(context).log("servis başlatılamadı: ${e.message}")
            false
        }

        fun stop(context: Context) {
            context.stopService(Intent(context, YankiService::class.java))
        }
    }
}

/** The buttons of the question; they also work on the lock screen. */
class AnswerReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        val yanki = Yanki.get(context)
        val result = goAsync()
        yanki.handler.post {
            when (intent.action) {
                HELP -> if (yanki.emergency.view.active) yanki.emergency.help(0, "")
                FINE -> if (yanki.emergency.view.active) yanki.emergency.fine(0, "")
                // The answer to a roll call; no emergency is running then.
                HELP_NOW -> yanki.emergency.help(0, "")
                FINE_NOW -> yanki.emergency.fine(0, "")
            }
            (context.getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager).cancel(YankiService.NOTIFICATION_ROLL_CALL)
            result.finish()
        }
    }

    companion object {
        const val FINE = "com.ocbstd.kokpit.FINE"
        const val HELP = "com.ocbstd.kokpit.HELP"
        const val FINE_NOW = "com.ocbstd.kokpit.FINE_NOW"
        const val HELP_NOW = "com.ocbstd.kokpit.HELP_NOW"
    }
}

/** Alarm that wakes a sleeping phone for a moment, see [YankiService.wake]. */
class WakeReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        Yanki.get(context).service?.wake()
    }
}

/** Turns Yankı back on after a reboot or an update of the app. */
class BootReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action != Intent.ACTION_BOOT_COMPLETED && intent.action != Intent.ACTION_MY_PACKAGE_REPLACED) return
        if (Yanki.get(context).enabled && YankiService.missingPermissions(context).isEmpty()) {
            YankiService.start(context)
        }
    }
}
