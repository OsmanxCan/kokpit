package com.ocbstd.kokpit

import android.Manifest
import android.annotation.SuppressLint
import android.app.KeyguardManager
import android.app.NotificationManager
import android.bluetooth.BluetoothAdapter
import android.bluetooth.BluetoothManager
import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.location.LocationManager
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.PowerManager
import android.provider.Settings
import android.view.WindowManager
import com.ocbstd.kokpit.yanki.ChatCore
import com.ocbstd.kokpit.yanki.ChatException
import com.ocbstd.kokpit.yanki.ChatSummary
import com.ocbstd.kokpit.yanki.Content
import com.ocbstd.kokpit.yanki.EmergencyCore
import com.ocbstd.kokpit.yanki.Locator
import com.ocbstd.kokpit.yanki.MeshCore
import com.ocbstd.kokpit.yanki.Person
import com.ocbstd.kokpit.yanki.ServerApi
import com.ocbstd.kokpit.yanki.ServerException
import com.ocbstd.kokpit.yanki.Trust
import com.ocbstd.kokpit.yanki.Yanki
import com.ocbstd.kokpit.yanki.YankiService
import io.flutter.embedding.android.FlutterActivity
import io.flutter.embedding.engine.FlutterEngine
import io.flutter.plugin.common.EventChannel
import io.flutter.plugin.common.MethodCall
import io.flutter.plugin.common.MethodChannel
import java.io.IOException
import java.util.Locale

/** Connects the Flutter screens to [YankiService]. */
class MainActivity : FlutterActivity() {
    private val yanki by lazy { Yanki.get(this) }
    private var shownChat: String? = null
    private var permissionResult: MethodChannel.Result? = null
    private var emergencyWanted = false
    private var unlockResult: MethodChannel.Result? = null

    /** Page of the panel behind a tapped notification. */
    private var link: String? = null

    override fun configureFlutterEngine(flutterEngine: FlutterEngine) {
        super.configureFlutterEngine(flutterEngine)
        val messenger = flutterEngine.dartExecutor.binaryMessenger
        MethodChannel(messenger, "kokpit/yanki").setMethodCallHandler(::handle)
        EventChannel(messenger, "kokpit/yanki/events").setStreamHandler(object : EventChannel.StreamHandler {
            override fun onListen(arguments: Any?, events: EventChannel.EventSink) {
                yanki.listener = {
                    if (it == Yanki.EMERGENCY) showOverLock()
                    events.success(it)
                }
            }

            override fun onCancel(arguments: Any?) {
                yanki.listener = null
            }
        })
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        // Before the window appears, otherwise the lock screen stays in front of it.
        showOverLock()
        emergencyWanted = savedInstanceState == null && intent.getBooleanExtra(SHOW_EMERGENCY, false)
        link = if (savedInstanceState == null) intent.getStringExtra(OPEN_LINK) else null
        super.onCreate(savedInstanceState)
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        showOverLock()
        if (intent.getBooleanExtra(SHOW_EMERGENCY, false)) {
            emergencyWanted = true
            yanki.changed(Yanki.EMERGENCY)
        }
        intent.getStringExtra(OPEN_LINK)?.let {
            link = it
            yanki.changed(LINK)
        }
    }

    /** During an emergency the app is usable without unlocking the phone; the screens show only that then. */
    private fun showOverLock() {
        val on = yanki.emergency.view.active
        if (Build.VERSION.SDK_INT >= 27) {
            setShowWhenLocked(on)
            setTurnScreenOn(on)
        } else {
            @Suppress("DEPRECATION")
            val flags = WindowManager.LayoutParams.FLAG_SHOW_WHEN_LOCKED or WindowManager.LayoutParams.FLAG_TURN_SCREEN_ON
            if (on) window.addFlags(flags) else window.clearFlags(flags)
        }
    }

    private fun locked() = (getSystemService(Context.KEYGUARD_SERVICE) as KeyguardManager).isKeyguardLocked

    override fun onDestroy() {
        yanki.listener = null
        super.onDestroy()
    }

    override fun onStart() {
        super.onStart()
        yanki.visibleChat = shownChat
        yanki.screen(true)
        // Some phones kill the service in the background; opening the app brings it back.
        // While it runs, this lets it use the location again.
        if (yanki.enabled && YankiService.missingPermissions(this).isEmpty()) {
            YankiService.start(this)
        }
        yanki.changed(Yanki.STATUS)
        yanki.changed(Yanki.CHATS)
    }

    override fun onStop() {
        yanki.visibleChat = null
        yanki.screen(false)
        super.onStop()
    }

    private fun handle(call: MethodCall, result: MethodChannel.Result) {
        when (call.method) {
            "status" -> result.success(status())
            "log" -> result.success(yanki.logLines)
            "setName" -> {
                val name = call.arguments<String>().orEmpty().trim()
                if (!Content.validName(name)) {
                    result.error("name", "Ad boş veya çok uzun", null)
                } else {
                    yanki.name = name
                    result.success(null)
                }
            }
            "requestPermissions" -> askPermissions(result)
            "start" -> {
                if (YankiService.missingPermissions(this).isNotEmpty()) {
                    result.error("permission", "Yakındaki cihazlar izni verilmedi", null)
                } else if (YankiService.start(this)) {
                    yanki.enabled = true
                    result.success(null)
                } else {
                    result.error("start", "Yankı başlatılamadı", null)
                }
            }
            "stop" -> {
                yanki.enabled = false
                YankiService.stop(this)
                result.success(null)
            }
            "chats" -> query(result, ::chats)
            "messages" -> query(result) { messages(call.arguments<String>()!!) }
            "contacts" -> query(result) {
                yanki.db.people().filter { it.trust == Trust.CONTACT || it.trust == Trust.BLOCKED }.map(::person)
            }
            "person" -> query(result) {
                val id = call.arguments<String>()!!
                yanki.db.person(id)?.let { person(it) + mapOf("safetyCode" to yanki.chats.safetyCode(id)) }
            }
            "group" -> query(result) {
                yanki.db.group(call.arguments<String>()!!)?.let { g ->
                    mapOf(
                        "id" to g.id,
                        "title" to g.title,
                        "members" to g.members.map { id ->
                            mapOf("id" to id, "name" to (if (id == yanki.myId) yanki.name else yanki.db.person(id)?.shownName ?: "?"))
                        },
                    )
                }
            }
            "send" -> query(result) {
                yanki.send(call.argument<String>("chat")!!, call.argument<String>("body")!!)
                null
            }
            "signIn" -> background(result) {
                val url = ServerApi.cleanUrl(call.argument<String>("url")!!)
                    ?: throw ChatException("Adres geçersiz. Örnek: kokpit.alanadin.com")
                yanki.signIn(
                    url, call.argument<String>("username")!!.trim(), call.argument<String>("password")!!,
                    call.argument<String>("code")!!.trim(), "${Build.MANUFACTURER} ${Build.MODEL}",
                )
            }
            "api" -> {
                val path = call.argument<String>("path")!!
                val account = yanki.account
                if (account == null) {
                    result.error("server", "Bir Kokpit sunucusuna bağlı değilsin", null)
                } else if (path != "/api/auth/me" && !AdminLock.open) {
                    result.error("locked", "Ekran kilidini aç", null)
                } else {
                    AdminLock.touch()
                    background(result) {
                        ServerApi(account.url, account.token).call(call.argument<String>("method")!!, path, call.argument<String>("body"))
                    }
                }
            }
            "unlock" -> unlock(result)
            "openPanel" -> {
                val admin = call.argument<Boolean>("admin")!!
                if (admin && !AdminLock.open) {
                    result.error("locked", "Ekran kilidini aç", null)
                } else {
                    startActivity(PanelActivity.intent(this, call.argument<String>("path")!!, admin))
                    result.success(null)
                }
            }
            "takeLink" -> {
                result.success(link)
                link = null
            }
            "signOut" -> background(result) { yanki.signOut() }
            "myCode" -> query(result) { yanki.chats.myCode }
            "addByCode" -> query(result) { yanki.chats.addByCode(call.arguments<String>()!!) }
            "addContact" -> query(result) { yanki.chats.addContact(call.arguments<String>()!!) }
            "block" -> query(result) {
                yanki.chats.update(call.arguments<String>()!!) { it.copy(trust = Trust.BLOCKED) }
            }
            "unblock" -> query(result) {
                yanki.chats.update(call.arguments<String>()!!) { it.copy(trust = Trust.SEEN) }
            }
            "rename" -> query(result) {
                val alias = call.argument<String>("name")!!.trim()
                if (alias.isNotEmpty() && !Content.validName(alias)) throw ChatException("Ad çok uzun")
                yanki.chats.update(call.argument<String>("id")!!) { it.copy(alias = alias) }
            }
            "verify" -> query(result) {
                yanki.chats.update(call.argument<String>("id")!!) { it.copy(verified = call.argument<Boolean>("on")!!) }
            }
            "createGroup" -> query(result) {
                yanki.chats.createGroup(call.argument<String>("title")!!, call.argument<List<String>>("members")!!)
            }
            "addMembers" -> query(result) {
                yanki.chats.addMembers(call.argument<String>("id")!!, call.argument<List<String>>("members")!!)
            }
            "deleteMessages" -> query(result) {
                yanki.db.deleteMessages(call.arguments<String>()!!)
                yanki.changed(Yanki.CHATS)
            }
            "openChat" -> {
                // Null when no conversation is on screen.
                val chat = call.arguments<String>()
                shownChat = chat
                yanki.visibleChat = chat
                if (chat != null) yanki.service?.clearNotification(chat)
                query(result) { chat?.let(yanki.db::markSeen) }
            }
            "emergency" -> result.success(emergency())
            "setEmergency" -> query(result) {
                val e = yanki.emergency
                call.argument<Boolean>("ready")?.let { e.ready = it }
                call.argument<Boolean>("autoReport")?.let { e.autoReport = it }
                call.argument<Boolean>("tellNearby")?.let { e.tellNearby = it }
                call.argument<List<String>>("untold")?.let { e.untold = it.toSet() }
                e.tick()
                yanki.changed(Yanki.EMERGENCY)
            }
            "fine" -> query(result) { yanki.emergency.fine(call.argument<Int>("people")!!, call.argument<String>("note")!!) }
            "help" -> query(result) { yanki.emergency.help(call.argument<Int>("people")!!, call.argument<String>("note")!!) }
            "dismiss" -> query(result) { yanki.emergency.dismiss() }
            "drill" -> query(result) { yanki.emergency.drill() }
            "whistle" -> query(result) { yanki.emergency.whistle(call.arguments<Boolean>()!!) }
            "statuses" -> query(result, ::statuses)
            "forgetStatus" -> query(result) {
                yanki.db.forgetStatus(call.arguments<String>()!!)
                yanki.changed(Yanki.EMERGENCY)
            }
            "signals" -> query(result) {
                yanki.service?.signals().orEmpty().map {
                    mapOf("node" to it.node, "rssi" to it.rssi, "ageMs" to it.ageMs.toInt(), "help" to it.help, "battery" to it.battery)
                }
            }
            "ring" -> query(result) { yanki.chats.ring(call.arguments<String>()!!) }
            "requestLocation" -> ask(
                result, REQUEST_LOCATION,
                listOf(Manifest.permission.ACCESS_FINE_LOCATION, Manifest.permission.ACCESS_COARSE_LOCATION),
            )
            "openFullScreenSettings" ->
                if (Build.VERSION.SDK_INT >= 34) {
                    open(result, Intent(Settings.ACTION_MANAGE_APP_USE_FULL_SCREEN_INTENT, packageUri()))
                } else {
                    result.success(null)
                }
            "dial" -> open(result, Intent(Intent.ACTION_DIAL, Uri.fromParts("tel", "112", null)))
            "openMap" -> {
                val at = "${call.argument<Double>("latitude")},${call.argument<Double>("longitude")}"
                open(result, Intent(Intent.ACTION_VIEW, Uri.parse("geo:$at?q=$at")))
            }
            "enableBluetooth" -> open(result, Intent(BluetoothAdapter.ACTION_REQUEST_ENABLE))
            "openLocationSettings" -> open(result, Intent(Settings.ACTION_LOCATION_SOURCE_SETTINGS))
            "openAppSettings" -> open(result, Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, packageUri()))
            "ignoreBattery" -> openBatteryDialog(result)
            else -> result.notImplemented()
        }
    }

    /** Asks for the phone's own lock (fingerprint, pattern, PIN), at most every few minutes. */
    private fun unlock(result: MethodChannel.Result) {
        if (AdminLock.open) {
            AdminLock.touch()
            return result.success(true)
        }
        @Suppress("DEPRECATION") // the replacement differs between versions; this one works on all
        val ask = (getSystemService(Context.KEYGUARD_SERVICE) as KeyguardManager)
            .createConfirmDeviceCredentialIntent("Kokpit", "Yönetici ekranını açmak için")
            ?: return result.error("lock", "Yönetici ekranları için önce telefonuna ekran kilidi kur", null)
        if (unlockResult != null) return result.error("lock", "Kilit ekranı zaten açık", null)
        unlockResult = result
        @Suppress("DEPRECATION")
        startActivityForResult(ask, REQUEST_UNLOCK)
    }

    @Deprecated("Deprecated in Java")
    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
        @Suppress("DEPRECATION")
        super.onActivityResult(requestCode, resultCode, data)
        if (requestCode != REQUEST_UNLOCK) return
        if (resultCode == RESULT_OK) AdminLock.unlock()
        unlockResult?.success(resultCode == RESULT_OK)
        unlockResult = null
    }

    private fun packageUri() = Uri.fromParts("package", packageName, null)

    @SuppressLint("BatteryLife")
    private fun openBatteryDialog(result: MethodChannel.Result) =
        open(result, Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS, packageUri()))

    private fun open(result: MethodChannel.Result, intent: Intent) {
        try {
            startActivity(intent)
            result.success(null)
        } catch (_: ActivityNotFoundException) {
            result.error("open", "Bu telefonda bu ekran yok", null)
        } catch (_: SecurityException) {
            result.error("open", "İzin gerekiyor", null)
        }
    }

    private fun status(): Map<String, Any?> {
        val s = yanki.service?.snapshot
        val power = getSystemService(Context.POWER_SERVICE) as PowerManager
        val adapter = (getSystemService(Context.BLUETOOTH_SERVICE) as? BluetoothManager)?.adapter
        return mapOf(
            "name" to yanki.name,
            "running" to (yanki.service != null),
            "supported" to (adapter != null),
            "bluetoothOn" to (adapter?.isEnabled == true),
            "locationNeeded" to locationNeeded(),
            "permissions" to YankiService.missingPermissions(this).isEmpty(),
            "batteryIgnored" to power.isIgnoringBatteryOptimizations(packageName),
            "advertising" to (s?.advertising ?: false),
            "scanning" to (s?.scanning ?: false),
            "connected" to s?.connected.orEmpty(),
            "nearby" to s?.nearby.orEmpty().map { mapOf("node" to it.node, "rssi" to it.rssi) },
            "account" to yanki.account?.let {
                mapOf("url" to it.url, "username" to it.username, "displayName" to it.displayName, "problem" to yanki.link?.problem)
            },
            "device" to "${Build.MANUFACTURER} ${Build.MODEL}, Android ${Build.VERSION.RELEASE}",
        )
    }

    /** Until Android 12, Bluetooth scanning finds nothing while the location switch is off. */
    private fun locationNeeded(): Boolean {
        if (Build.VERSION.SDK_INT >= 31) return false
        val manager = getSystemService(Context.LOCATION_SERVICE) as LocationManager
        return if (Build.VERSION.SDK_INT >= 28) {
            !manager.isLocationEnabled
        } else {
            !manager.isProviderEnabled(LocationManager.GPS_PROVIDER) &&
                !manager.isProviderEnabled(LocationManager.NETWORK_PROVIDER)
        }
    }

    /** Runs on the mesh thread, answers on the main thread. */
    private fun query(result: MethodChannel.Result, block: () -> Any?) {
        yanki.handler.post {
            try {
                val value = block().takeIf { it != Unit }
                runOnUiThread { result.success(value) }
            } catch (e: ChatException) {
                runOnUiThread { result.error("chat", e.message, null) }
            }
        }
    }

    /** For work that waits for the network. */
    private fun background(result: MethodChannel.Result, block: () -> Any?) {
        Thread {
            var value: Any? = null
            val error = try {
                value = block().takeIf { it != Unit }
                null
            } catch (e: ChatException) {
                e.message
            } catch (e: ServerException) {
                e.message
            } catch (e: IOException) {
                "Sunucuya ulaşılamadı: ${e.message}"
            }
            runOnUiThread { if (error == null) result.success(value) else result.error("server", error, null) }
        }.start()
    }

    private fun chats(): List<Map<String, Any?>> {
        val db = yanki.db
        val list = mutableListOf(chat(db.summary(ChatCore.OPEN_ROOM), "Açık oda", "open"))
        db.serverChats().mapTo(list) { chat(db.summary(it.chat), it.title, "server") }
        db.groups().mapTo(list) { chat(db.summary("g:${it.id}"), it.title, "group") }
        for (p in db.people()) {
            if (p.trust != Trust.CONTACT && p.trust != Trust.REQUEST) continue
            list += chat(db.summary("u:${p.id}"), p.shownName, if (p.trust == Trust.REQUEST) "request" else "contact") +
                ("verified" to p.verified)
        }
        return list
    }

    private fun chat(s: ChatSummary, title: String, kind: String): Map<String, Any?> = mapOf(
        "id" to s.chat,
        "title" to title,
        "kind" to kind,
        "unread" to s.unread,
        "lastBody" to s.last?.body,
        "lastOwn" to (s.last?.own ?: false),
        "lastAt" to s.last?.createdAt,
        "verified" to false,
    )

    private fun person(p: Person): Map<String, Any?> = mapOf(
        "id" to p.id,
        "name" to p.name,
        "shownName" to p.shownName,
        "alias" to p.alias,
        "trust" to p.trust.name.lowercase(Locale.ROOT),
        "verified" to p.verified,
    )

    private fun messages(chat: String): List<Map<String, Any?>> {
        val people = HashMap<String, Person?>()
        return yanki.db.messages(chat, 500).map { (m, delivered) ->
            val sender = people.getOrPut(m.senderId) { yanki.db.person(m.senderId) }
            mapOf(
                "id" to m.id,
                "senderId" to m.senderId,
                "senderName" to (sender?.shownName ?: m.senderName),
                "known" to (sender?.trust == Trust.CONTACT),
                "body" to m.body,
                "createdAt" to m.createdAt,
                "receivedAt" to m.receivedAt,
                "hops" to m.hops,
                "own" to m.own,
                "delivered" to delivered,
            )
        }
    }

    private fun emergency(): Map<String, Any?> {
        val e = yanki.emergency
        // Shown once per notification that was tapped.
        val wanted = emergencyWanted
        emergencyWanted = false
        return mapOf(
            "state" to e.view.state.name.lowercase(Locale.ROOT),
            "reason" to e.view.reason,
            "since" to e.view.since,
            "drill" to e.view.drill,
            "wanted" to wanted,
            "locked" to (e.view.active && locked()),
            "ready" to e.ready,
            "autoReport" to e.autoReport,
            "tellNearby" to e.tellNearby,
            "untold" to e.untold.toList(),
            "location" to e.locator.allowed,
            "placeAt" to e.locator.last?.at,
            "accuracyM" to e.locator.last?.accuracyM,
            "fullScreen" to (
                Build.VERSION.SDK_INT < 34 ||
                    (getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager).canUseFullScreenIntent()
                ),
            "answerMs" to EmergencyCore.ANSWER_MS,
        )
    }

    private fun statuses(): List<Map<String, Any?>> {
        val here = yanki.emergency.locator.last
        val signals = yanki.service?.snapshot?.nearby.orEmpty().associateBy { it.node }
        return yanki.db.statuses(System.currentTimeMillis() - MeshCore.LIFETIME_MS).map { s ->
            val person = yanki.db.person(s.personId)
            val place = s.status.place
            mapOf(
                "id" to s.personId,
                "name" to (person?.shownName ?: s.status.name),
                "known" to (person?.trust == Trust.CONTACT),
                "condition" to s.status.condition.name.lowercase(Locale.ROOT),
                "battery" to s.status.battery,
                "people" to s.status.people,
                "note" to s.status.note,
                "at" to s.at,
                "beacon" to s.status.beacon,
                "near" to (s.status.beacon in signals),
                "latitude" to place?.latitude,
                "longitude" to place?.longitude,
                "accuracyM" to place?.accuracyM,
                "placeAt" to place?.at,
                "distanceKm" to (if (place != null) here?.distanceKm(place.latitude, place.longitude) else null),
                "direction" to (if (place != null) here?.directionTo(place.latitude, place.longitude) else null),
            )
        }
    }

    private fun askPermissions(result: MethodChannel.Result) {
        val wanted = YankiService.missingPermissions(this).toMutableList()
        if (Build.VERSION.SDK_INT >= 33 &&
            checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED
        ) {
            wanted.add(Manifest.permission.POST_NOTIFICATIONS)
        }
        if (wanted.isEmpty()) return result.success(true)
        ask(result, REQUEST_PERMISSIONS, wanted)
    }

    private fun ask(result: MethodChannel.Result, code: Int, permissions: List<String>) {
        if (permissionResult != null) return result.error("permission", "İzin penceresi zaten açık", null)
        permissionResult = result
        requestPermissions(permissions.toTypedArray(), code)
    }

    override fun onRequestPermissionsResult(requestCode: Int, permissions: Array<out String>, grantResults: IntArray) {
        super.onRequestPermissionsResult(requestCode, permissions, grantResults)
        permissionResult?.success(
            when (requestCode) {
                REQUEST_PERMISSIONS -> YankiService.missingPermissions(this).isEmpty()
                REQUEST_LOCATION -> {
                    // The running service may use it from now on.
                    if (yanki.service != null) YankiService.start(this)
                    yanki.handler.post { yanki.emergency.locator.seek() }
                    Locator.allowed(this)
                }
                else -> return
            },
        )
        permissionResult = null
    }

    companion object {
        private const val REQUEST_PERMISSIONS = 100
        private const val REQUEST_LOCATION = 101
        private const val REQUEST_UNLOCK = 102
        private const val LINK = "link"

        /** Intent extra: a page of the panel. */
        const val OPEN_LINK = "link"

        /** Intent extra: open the emergency screen. */
        const val SHOW_EMERGENCY = "emergency"
    }
}
