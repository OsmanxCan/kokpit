package com.ocbstd.kokpit.yanki

import android.annotation.SuppressLint
import android.bluetooth.BluetoothDevice
import android.bluetooth.BluetoothGatt
import android.bluetooth.BluetoothGattCallback
import android.bluetooth.BluetoothGattCharacteristic
import android.bluetooth.BluetoothGattDescriptor
import android.bluetooth.BluetoothGattServer
import android.bluetooth.BluetoothGattServerCallback
import android.bluetooth.BluetoothGattService
import android.bluetooth.BluetoothManager
import android.bluetooth.BluetoothProfile
import android.bluetooth.BluetoothStatusCodes
import android.bluetooth.le.AdvertiseCallback
import android.bluetooth.le.AdvertiseData
import android.bluetooth.le.AdvertiseSettings
import android.bluetooth.le.BluetoothLeAdvertiser
import android.bluetooth.le.BluetoothLeScanner
import android.bluetooth.le.ScanCallback
import android.bluetooth.le.ScanFilter
import android.bluetooth.le.ScanResult
import android.bluetooth.le.ScanSettings
import android.content.Context
import android.os.Build
import android.os.Handler
import android.os.ParcelUuid
import android.os.SystemClock
import java.util.UUID
import kotlin.math.roundToInt

/** A phone heard over Bluetooth, connected or not. */
data class NearbyPhone(
    val node: String,
    /** Averaged over the last seconds. */
    val rssi: Int,
    /** Milliseconds since it was last heard. */
    val ageMs: Long,
    /** Its owner needs help. */
    val help: Boolean,
    val battery: Int?,
)

/**
 * Finds nearby phones over Bluetooth Low Energy and opens [Link]s to them.
 *
 * Every phone advertises, scans, and runs a GATT server. The connecting side writes to [RX] and
 * receives notifications from [TX]. All state is touched only on [handler]'s thread; Bluetooth
 * callbacks arrive on other threads and are posted there, which also keeps their order.
 *
 * The caller must hold the Bluetooth permissions before calling [start].
 */
@SuppressLint("MissingPermission")
class BleTransport(
    private val context: Context,
    private val handler: Handler,
    private val nodeId: String,
    private val events: Events,
) {
    interface Events {
        fun opened(link: Link)
        fun received(linkId: String, bytes: ByteArray)
        fun closed(linkId: String)
        fun isConnectedTo(node: String): Boolean
        fun onNearbyChanged()

        /** Someone nearby signals for help. Comes with every reading. */
        fun onHelp(node: String, rssi: Int)

        /** Something happened on the radio; keep the CPU awake long enough to finish. */
        fun onActivity()
        fun log(text: String)
    }

    private val manager = context.getSystemService(Context.BLUETOOTH_SERVICE) as BluetoothManager
    private var running = false
    private var linkNo = 0

    private var server: BluetoothGattServer? = null
    private var tx: BluetoothGattCharacteristic? = null
    private var advertiser: BluetoothLeAdvertiser? = null
    private var scanner: BluetoothLeScanner? = null
    private var scanStartedAt = 0L
    private var scanMode = ScanSettings.SCAN_MODE_BALANCED
    private var finderUntil = 0L

    /** What this phone tells everyone who listens; null: nothing. See [signal]. */
    private var helpSignal: HelpSignal? = null

    private data class HelpSignal(val battery: Int?, val saving: Boolean)

    var advertising = false
        private set
    var scanning = false
        private set

    private class Candidate(
        val device: BluetoothDevice,
        val node: String?,
        val rssi: Double,
        val help: Boolean,
        val battery: Int?,
        val firstSeen: Long,
        val lastSeen: Long,
    )

    /** Keyed by node id, or by address when the other phone cannot advertise its id (iPhone). */
    private val candidates = HashMap<String, Candidate>()
    private val retryAt = HashMap<String, Long>()
    private val failures = HashMap<String, Int>()
    private val outgoing = LinkedHashMap<String, OutgoingLink>()
    private val incoming = LinkedHashMap<String, IncomingLink>()
    private val serverMtu = HashMap<String, Int>()

    val nearby: List<NearbyPhone>
        get() {
            val limit = uptime() - SEEN_MS
            return candidates.values.filter { it.lastSeen >= limit && it.node != null }
                .map { NearbyPhone(it.node!!, it.rssi.roundToInt(), uptime() - it.lastSeen, it.help, it.battery) }
        }

    fun start() {
        if (running) return
        running = true
        startServer()
        startAdvertising()
        startScan()
        handler.postDelayed(ticker, TICK_MS)
    }

    fun stop() {
        if (!running) return
        running = false
        handler.removeCallbacks(ticker)
        stopScan()
        try {
            advertiser?.stopAdvertising(advertiseCallback)
        } catch (e: RuntimeException) {
            events.log("yayın durdurulamadı: ${e.message}")
        }
        advertising = false
        outgoing.values.toList().forEach { it.close("durduruldu") }
        incoming.values.toList().forEach { it.close("durduruldu") }
        try {
            server?.close()
        } catch (e: RuntimeException) {
            events.log("sunucu kapatılamadı: ${e.message}")
        }
        server = null
        candidates.clear()
        retryAt.clear()
        failures.clear()
        serverMtu.clear()
    }

    /** Called regularly, also from an alarm because timers sleep together with the CPU. */
    fun tick() {
        if (!running) return
        val t = uptime()
        // Android quietly turns long scans into "opportunistic" ones that find nothing.
        if (!scanning || t - scanStartedAt > RESCAN_MS || scanMode != wantedScanMode()) {
            stopScan()
            startScan()
        }
        if (!advertising) startAdvertising()
        outgoing.values.filter { !it.ready && t - it.startedAt > CONNECT_TIMEOUT_MS }
            .forEach { it.fail("zaman aşımı") }
        if (candidates.values.removeAll { t - it.lastSeen > FORGET_MS }) events.onNearbyChanged()
        makeRoom(t)
        connectNext()
    }

    private val ticker = object : Runnable {
        override fun run() {
            tick()
            if (running) handler.postDelayed(this, TICK_MS)
        }
    }

    /** A searcher looks at signal strengths: listen without pauses for the next seconds. */
    fun finder() {
        val on = uptime() < finderUntil
        finderUntil = uptime() + FINDER_MS
        if (!on) {
            events.log("arama modu")
            tick()
        }
    }

    private fun wantedScanMode() = when {
        uptime() < finderUntil -> ScanSettings.SCAN_MODE_LOW_LATENCY
        helpSignal?.saving == true -> ScanSettings.SCAN_MODE_LOW_POWER
        else -> ScanSettings.SCAN_MODE_BALANCED
    }

    /** Signals for help or stops it. [saving]: the battery is nearly empty. */
    fun signal(help: Boolean, battery: Int?, saving: Boolean) {
        val next = if (help) HelpSignal(battery, saving) else null
        if (next == helpSignal) return
        helpSignal = next
        if (!running) return
        try {
            advertiser?.stopAdvertising(advertiseCallback)
        } catch (e: RuntimeException) {
            events.log("yayın durdurulamadı: ${e.message}")
        }
        advertising = false
        startAdvertising()
    }

    // ---- advertising -------------------------------------------------------------------------

    private fun startAdvertising() {
        val adapter = manager.adapter ?: return
        val adv = adapter.bluetoothLeAdvertiser
        if (adv == null) {
            events.log("bu telefon Bluetooth yayını yapamıyor; diğer telefonlara kendisi bağlanacak")
            return
        }
        advertiser = adv
        val settings = AdvertiseSettings.Builder()
            .setAdvertiseMode(
                if (helpSignal?.saving == true) AdvertiseSettings.ADVERTISE_MODE_LOW_POWER else AdvertiseSettings.ADVERTISE_MODE_BALANCED,
            )
            .setTxPowerLevel(AdvertiseSettings.ADVERTISE_TX_POWER_HIGH)
            .setConnectable(true)
            .setTimeout(0)
            .build()
        val data = AdvertiseData.Builder().addServiceUuid(ParcelUuid(SERVICE)).build()
        val scanResponse = AdvertiseData.Builder()
            .addServiceData(ParcelUuid(SERVICE), Beacon.encode(nodeId, helpSignal != null, helpSignal?.battery)).build()
        try {
            adv.startAdvertising(settings, data, scanResponse, advertiseCallback)
        } catch (e: RuntimeException) {
            events.log("yayın başlatılamadı: ${e.message}")
        }
    }

    private val advertiseCallback = object : AdvertiseCallback() {
        override fun onStartSuccess(settingsInEffect: AdvertiseSettings?) {
            handler.post {
                advertising = running
                events.log("yayın başladı")
                events.onNearbyChanged()
            }
        }

        override fun onStartFailure(errorCode: Int) {
            handler.post {
                advertising = errorCode == ADVERTISE_FAILED_ALREADY_STARTED
                if (!advertising) events.log("yayın hatası: $errorCode")
                events.onNearbyChanged()
            }
        }
    }

    // ---- scanning ----------------------------------------------------------------------------

    private fun startScan() {
        val s = manager.adapter?.bluetoothLeScanner ?: return
        val mode = wantedScanMode()
        // Without a filter Android stops delivering results when the screen is off.
        val filter = ScanFilter.Builder().setServiceUuid(ParcelUuid(SERVICE)).build()
        val settings = ScanSettings.Builder().setScanMode(mode).build()
        try {
            s.startScan(listOf(filter), settings, scanCallback)
            scanner = s
            scanning = true
            scanStartedAt = uptime()
            scanMode = mode
        } catch (e: RuntimeException) {
            events.log("tarama başlatılamadı: ${e.message}")
        }
    }

    private fun stopScan() {
        try {
            scanner?.stopScan(scanCallback)
        } catch (e: RuntimeException) {
            events.log("tarama durdurulamadı: ${e.message}")
        }
        scanner = null
        scanning = false
    }

    private val scanCallback = object : ScanCallback() {
        override fun onScanResult(callbackType: Int, result: ScanResult) {
            handler.post { seen(result) }
        }

        override fun onScanFailed(errorCode: Int) {
            handler.post {
                if (errorCode != SCAN_FAILED_ALREADY_STARTED) {
                    scanning = false
                    events.log("tarama hatası: $errorCode")
                }
            }
        }
    }

    private fun seen(result: ScanResult) {
        if (!running) return
        val beacon = result.scanRecord?.getServiceData(ParcelUuid(SERVICE))?.let(Beacon::decode)
        val node = beacon?.node
        if (node == nodeId) return
        val key = node ?: result.device.address
        val old = candidates[key]
        val t = uptime()
        // Single readings jump by 10 dBm and more.
        val rssi = if (old != null && t - old.lastSeen < SMOOTH_MS) old.rssi * 0.7 + result.rssi * 0.3 else result.rssi.toDouble()
        candidates[key] = Candidate(result.device, node, rssi, beacon?.help == true, beacon?.battery, old?.firstSeen ?: t, t)
        if (node != null && beacon.help) events.onHelp(node, rssi.roundToInt())
        if (old == null) {
            events.log("telefon bulundu: ${MeshCore.short(node)} (${result.rssi} dBm)")
            events.onNearbyChanged()
        }
        connectNext()
    }

    // ---- choosing whom to connect to ----------------------------------------------------------

    private fun connectNext() {
        if (!running || outgoing.size >= MAX_OUTGOING || outgoing.values.any { !it.ready }) return
        val t = uptime()
        val next = candidates.entries.filter { (key, c) -> wants(key, c, t) }
            .maxByOrNull { it.value.rssi } ?: return
        events.onActivity()
        val link = OutgoingLink(next.key, next.value.device)
        outgoing[link.id] = link
        link.connect()
    }

    private fun wants(key: String, c: Candidate, t: Long): Boolean {
        if (t - c.lastSeen > FRESH_MS || t < (retryAt[key] ?: 0)) return false
        if (outgoing.values.any { it.key == key }) return false
        val node = c.node ?: return true
        if (events.isConnectedTo(node)) return false
        // Only the phone with the larger id connects at once, so both don't try together. The other
        // one still tries after a while: the first phone may be unable to see it.
        return nodeId > node || t - c.firstSeen > YIELD_MS
    }

    /** With many phones around, take turns instead of staying with the first few. */
    private fun makeRoom(t: Long) {
        if (outgoing.size < MAX_OUTGOING || candidates.none { (key, c) -> wants(key, c, t) }) return
        val oldest = outgoing.values.filter { it.ready && it.idle && t - it.startedAt > TURN_MS }
            .minByOrNull { it.startedAt } ?: return
        retryAt[oldest.key] = t + TURN_MS
        oldest.close("sıra başkasında")
    }

    private fun failed(key: String) {
        val n = (failures[key] ?: 0) + 1
        failures[key] = n
        retryAt[key] = uptime() + (RETRY_MS shl (n - 1).coerceAtMost(4))
    }

    // ---- outgoing connections ------------------------------------------------------------------

    private inner class OutgoingLink(val key: String, val device: BluetoothDevice) :
        BluetoothGattCallback(), Link {
        override val id = "out-${++linkNo}"
        override val outgoing = true
        val startedAt = uptime()
        var ready = false
        private var gatt: BluetoothGatt? = null
        private var rx: BluetoothGattCharacteristic? = null
        private var payload = MIN_PAYLOAD
        private var done = false
        private var writing = false
        private var discovering = false
        private val queue = ChunkQueue()
        val idle get() = !writing && queue.isEmpty

        fun connect() {
            gatt = try {
                device.connectGatt(context, false, this, BluetoothDevice.TRANSPORT_LE)
            } catch (e: RuntimeException) {
                null
            }
            if (gatt == null) fail("bağlantı açılamadı")
        }

        override fun send(bytes: ByteArray) {
            queue.add(bytes)
            writeNext()
        }

        override fun close(reason: String) = finish(reason)

        fun fail(reason: String) {
            if (done) return
            failed(key)
            finish(reason)
        }

        private fun finish(reason: String) {
            if (done) return
            done = true
            this@BleTransport.outgoing.remove(id)
            events.log("bağlantı bitti ($id): $reason")
            try {
                gatt?.disconnect()
                gatt?.close()
            } catch (e: RuntimeException) {
                events.log("bağlantı kapatılamadı: ${e.message}")
            }
            if (ready) events.closed(id)
            handler.post { connectNext() }
        }

        private fun step(block: () -> Unit) {
            handler.post {
                if (!done) {
                    events.onActivity()
                    try {
                        block()
                    } catch (e: RuntimeException) {
                        fail("beklenmeyen hata: ${e.message}")
                    }
                }
            }
        }

        private fun discover(g: BluetoothGatt) {
            if (discovering) return
            discovering = true
            if (!g.discoverServices()) fail("servisler okunamadı")
        }

        override fun onConnectionStateChange(g: BluetoothGatt, status: Int, newState: Int) = step {
            if (newState == BluetoothProfile.STATE_CONNECTED && status == BluetoothGatt.GATT_SUCCESS) {
                if (!g.requestMtu(WANTED_MTU)) discover(g)
            } else if (newState == BluetoothProfile.STATE_DISCONNECTED) {
                if (ready) {
                    // Moved out of range: try again as soon as it is seen again.
                    retryAt[key] = uptime() + RECONNECT_MS
                    finish("menzilden çıktı ($status)")
                } else {
                    fail("bağlanamadı ($status)")
                }
            }
        }

        override fun onMtuChanged(g: BluetoothGatt, mtu: Int, status: Int) = step {
            if (status == BluetoothGatt.GATT_SUCCESS) payload = payloadFor(mtu)
            discover(g)
        }

        override fun onServicesDiscovered(g: BluetoothGatt, status: Int) = step {
            val service = g.getService(SERVICE)
            val txChar = service?.getCharacteristic(TX)
            val cccd = txChar?.getDescriptor(CCCD)
            rx = service?.getCharacteristic(RX)
            if (rx == null || txChar == null || cccd == null) {
                fail("uygulama servisi yok")
            } else if (!g.setCharacteristicNotification(txChar, true) || !writeCccd(g, cccd)) {
                fail("bildirimler açılamadı")
            }
        }

        override fun onDescriptorWrite(g: BluetoothGatt, d: BluetoothGattDescriptor, status: Int) = step {
            if (status != BluetoothGatt.GATT_SUCCESS) {
                fail("bildirimler açılamadı ($status)")
            } else if (!ready) {
                ready = true
                failures.remove(key)
                events.log("bağlandı ($id), parça $payload bayt")
                events.opened(this@OutgoingLink)
                connectNext()
            }
        }

        override fun onCharacteristicWrite(g: BluetoothGatt, c: BluetoothGattCharacteristic, status: Int) = step {
            writing = false
            if (status == BluetoothGatt.GATT_SUCCESS) writeNext() else fail("yazma hatası ($status)")
        }

        // Android 13 and later call this one only.
        override fun onCharacteristicChanged(g: BluetoothGatt, c: BluetoothGattCharacteristic, value: ByteArray) =
            step { events.received(id, value) }

        @Deprecated("Called by Android 12 and earlier")
        override fun onCharacteristicChanged(g: BluetoothGatt, c: BluetoothGattCharacteristic) {
            if (Build.VERSION.SDK_INT >= 33) return
            @Suppress("DEPRECATION")
            val value = c.value?.copyOf() ?: return
            step { events.received(id, value) }
        }

        private fun writeNext() {
            if (done || writing || !ready) return
            val g = gatt ?: return
            val c = rx ?: return
            val chunk = queue.next(payload) ?: return
            writing = true
            val type = BluetoothGattCharacteristic.WRITE_TYPE_DEFAULT
            val ok = if (Build.VERSION.SDK_INT >= 33) {
                g.writeCharacteristic(c, chunk, type) == BluetoothStatusCodes.SUCCESS
            } else {
                @Suppress("DEPRECATION")
                run {
                    c.writeType = type
                    c.value = chunk
                    g.writeCharacteristic(c)
                }
            }
            // Not from inside send(): the caller may still be going through its list of links.
            if (!ok) handler.post { fail("yazılamadı") }
        }
    }

    private fun writeCccd(g: BluetoothGatt, d: BluetoothGattDescriptor): Boolean {
        val value = BluetoothGattDescriptor.ENABLE_NOTIFICATION_VALUE
        if (Build.VERSION.SDK_INT >= 33) return g.writeDescriptor(d, value) == BluetoothStatusCodes.SUCCESS
        @Suppress("DEPRECATION")
        return run {
            d.value = value
            g.writeDescriptor(d)
        }
    }

    // ---- incoming connections --------------------------------------------------------------------

    private fun startServer() {
        val txChar = BluetoothGattCharacteristic(
            TX, BluetoothGattCharacteristic.PROPERTY_NOTIFY, BluetoothGattCharacteristic.PERMISSION_READ,
        )
        txChar.addDescriptor(
            BluetoothGattDescriptor(
                CCCD, BluetoothGattDescriptor.PERMISSION_READ or BluetoothGattDescriptor.PERMISSION_WRITE,
            ),
        )
        val service = BluetoothGattService(SERVICE, BluetoothGattService.SERVICE_TYPE_PRIMARY)
        service.addCharacteristic(
            BluetoothGattCharacteristic(
                RX, BluetoothGattCharacteristic.PROPERTY_WRITE, BluetoothGattCharacteristic.PERMISSION_WRITE,
            ),
        )
        service.addCharacteristic(txChar)
        tx = txChar
        try {
            server = manager.openGattServer(context, serverCallback)
            if (server?.addService(service) != true) events.log("Bluetooth servisi açılamadı")
        } catch (e: RuntimeException) {
            events.log("Bluetooth servisi açılamadı: ${e.message}")
        }
    }

    private inner class IncomingLink(val device: BluetoothDevice) : Link {
        override val id = "in-${++linkNo}"
        override val outgoing = false
        private val queue = ChunkQueue()
        private var notifying = false
        var done = false
            private set

        override fun send(bytes: ByteArray) {
            queue.add(bytes)
            notifyNext()
        }

        fun sent(ok: Boolean) {
            notifying = false
            if (ok) notifyNext() else close("bildirim hatası")
        }

        override fun close(reason: String) {
            if (done) return
            done = true
            incoming.remove(device.address)
            events.log("bağlantı bitti ($id): $reason")
            try {
                server?.cancelConnection(device)
            } catch (e: RuntimeException) {
                events.log("bağlantı kapatılamadı: ${e.message}")
            }
            events.closed(id)
        }

        private fun notifyNext() {
            if (done || notifying) return
            val s = server ?: return
            val c = tx ?: return
            val chunk = queue.next(serverMtu[device.address] ?: MIN_PAYLOAD) ?: return
            notifying = true
            val ok = if (Build.VERSION.SDK_INT >= 33) {
                s.notifyCharacteristicChanged(device, c, false, chunk) == BluetoothStatusCodes.SUCCESS
            } else {
                @Suppress("DEPRECATION")
                run {
                    c.value = chunk
                    s.notifyCharacteristicChanged(device, c, false)
                }
            }
            if (!ok) handler.post { close("bildirim gönderilemedi") }
        }
    }

    private val serverCallback = object : BluetoothGattServerCallback() {
        private fun post(block: () -> Unit) {
            handler.post {
                if (running) {
                    events.onActivity()
                    block()
                }
            }
        }

        private fun reply(device: BluetoothDevice, requestId: Int, status: Int, value: ByteArray? = null) {
            try {
                server?.sendResponse(device, requestId, status, 0, value)
            } catch (e: RuntimeException) {
                events.log("yanıt gönderilemedi: ${e.message}")
            }
        }

        // Also called for phones we connected to ourselves, so a link is opened only once the other
        // side turns on notifications.
        override fun onConnectionStateChange(device: BluetoothDevice, status: Int, newState: Int) = post {
            if (newState == BluetoothProfile.STATE_DISCONNECTED) {
                serverMtu.remove(device.address)
                incoming[device.address]?.close("karşı taraf ayrıldı")
            }
        }

        override fun onMtuChanged(device: BluetoothDevice, mtu: Int) = post {
            serverMtu[device.address] = payloadFor(mtu)
        }

        override fun onDescriptorWriteRequest(
            device: BluetoothDevice, requestId: Int, descriptor: BluetoothGattDescriptor,
            preparedWrite: Boolean, responseNeeded: Boolean, offset: Int, value: ByteArray,
        ) {
            val on = value.contentEquals(BluetoothGattDescriptor.ENABLE_NOTIFICATION_VALUE)
            post {
                if (responseNeeded) reply(device, requestId, BluetoothGatt.GATT_SUCCESS)
                val old = incoming[device.address]
                if (!on) {
                    old?.close("karşı taraf kapattı")
                } else if (old == null) {
                    val link = IncomingLink(device)
                    incoming[device.address] = link
                    events.log("bir telefon bağlandı (${link.id})")
                    events.opened(link)
                }
            }
        }

        override fun onDescriptorReadRequest(
            device: BluetoothDevice, requestId: Int, offset: Int, descriptor: BluetoothGattDescriptor,
        ) = post {
            val on = incoming.containsKey(device.address)
            reply(
                device, requestId, BluetoothGatt.GATT_SUCCESS,
                if (on) BluetoothGattDescriptor.ENABLE_NOTIFICATION_VALUE
                else BluetoothGattDescriptor.DISABLE_NOTIFICATION_VALUE,
            )
        }

        override fun onCharacteristicWriteRequest(
            device: BluetoothDevice, requestId: Int, characteristic: BluetoothGattCharacteristic,
            preparedWrite: Boolean, responseNeeded: Boolean, offset: Int, value: ByteArray,
        ) {
            val data = value.copyOf()
            post {
                val link = incoming[device.address]
                val ok = link != null && !preparedWrite && offset == 0 && characteristic.uuid == RX
                if (responseNeeded) {
                    reply(device, requestId, if (ok) BluetoothGatt.GATT_SUCCESS else BluetoothGatt.GATT_FAILURE)
                }
                if (ok) events.received(link!!.id, data)
            }
        }

        override fun onNotificationSent(device: BluetoothDevice, status: Int) = post {
            incoming[device.address]?.sent(status == BluetoothGatt.GATT_SUCCESS)
        }
    }

    companion object {
        /** Fixed forever: phones find each other by this. */
        val SERVICE: UUID = UUID.fromString("6b6f6b70-6974-4d79-8a6e-6b6900000001")
        val RX: UUID = UUID.fromString("6b6f6b70-6974-4d79-8a6e-6b6900000002")
        val TX: UUID = UUID.fromString("6b6f6b70-6974-4d79-8a6e-6b6900000003")
        val CCCD: UUID = UUID.fromString("00002902-0000-1000-8000-00805f9b34fb")

        private const val WANTED_MTU = 517
        private const val MIN_PAYLOAD = 20
        private const val MAX_OUTGOING = 3

        private const val TICK_MS = 15_000L
        private const val FINDER_MS = 20_000L
        private const val SMOOTH_MS = 4_000L
        private const val RESCAN_MS = 5 * 60_000L
        private const val CONNECT_TIMEOUT_MS = 30_000L
        private const val YIELD_MS = 20_000L
        private const val TURN_MS = 60_000L
        private const val RETRY_MS = 5_000L
        private const val RECONNECT_MS = 3_000L

        /** A phone's address changes regularly, so only connect to one heard recently. */
        private const val FRESH_MS = 20_000L
        private const val SEEN_MS = 60_000L
        private const val FORGET_MS = 5 * 60_000L

        private fun payloadFor(mtu: Int) = (mtu - 3).coerceIn(MIN_PAYLOAD, 512)

        // Keeps counting while the phone sleeps.
        private fun uptime() = SystemClock.elapsedRealtime()
    }
}
