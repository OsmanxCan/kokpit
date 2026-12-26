package com.ocbstd.kokpit.yanki

/** A two-way connection to one nearby phone. Bytes must arrive in order. */
interface Link {
    val id: String

    /** True when this phone opened the connection. */
    val outgoing: Boolean

    fun send(bytes: ByteArray)
    fun close(reason: String)
}

/** Packets waiting to be passed on, our own and other people's. */
interface PacketStore {
    /** Returns false when the packet is already known. */
    fun add(packet: Packet, own: Boolean): Boolean

    /** Also true for a packet that was dropped to save space. */
    fun has(id: MessageId): Boolean

    /** Most important first, then newest; only packets created after [since]. */
    fun waiting(since: Long, limit: Int): List<Packet>
}

/**
 * Spreads messages between phones without a server.
 *
 * When two phones meet they tell each other which messages they have and send what is missing, so a
 * message also travels inside a pocket: no unbroken chain of phones is needed. A message is accepted
 * once per phone, which stops loops without a hop limit. Old messages are no longer passed on.
 *
 * Has no Android dependency. Not thread safe: call it from a single thread.
 */
class MeshCore(
    /** Random id of this run; also used to decide which of two duplicate connections survives. */
    val nodeId: String,
    private val store: PacketStore,
    private val now: () -> Long,
    private val listener: Listener,
) {
    interface Listener {
        /** Decides whether a packet deserves to be kept and passed on. */
        fun accept(packet: Packet): Boolean

        /** A packet seen for the first time. It may not be meant for this phone. */
        fun onPacket(packet: Packet)
        fun onPeersChanged()

        /** A neighbour noticed strong shaking. */
        fun onShake(node: String)
        fun log(text: String)
    }

    private class Peer(val link: Link) {
        lateinit var reader: FrameReader
        var node: String? = null
        var synced = false
        val known = HashSet<MessageId>()
        var windowStart = 0L
        var windowCount = 0
    }

    private val peers = LinkedHashMap<String, Peer>()

    /** Node ids of the phones we are talking to right now. */
    val connectedNodes: List<String> get() = peers.values.mapNotNull { it.node }.distinct()

    fun isConnectedTo(node: String) = peers.values.any { it.node == node }

    fun opened(link: Link) {
        val peer = Peer(link)
        peer.reader = FrameReader { type, payload -> handle(peer, type, payload) }
        peers[link.id] = peer
        link.send(Frame.encode(Frame.HELLO, byteArrayOf(PROTOCOL) + nodeId.fromHex()))
        val ids = store.waiting(now() - LIFETIME_MS, MAX_OFFERED).map { it.id }
        for (part in ids.chunked(IDS_PER_FRAME)) {
            link.send(Frame.encode(Frame.HAVE, part.fold(ByteArray(0)) { a, id -> a + id.bytes }))
        }
        link.send(Frame.encode(Frame.HAVE_END))
    }

    fun received(linkId: String, bytes: ByteArray) {
        val peer = peers[linkId] ?: return
        if (!peer.reader.feed(bytes)) drop(peer, "bozuk veri")
    }

    fun closed(linkId: String) {
        if (peers.remove(linkId) != null) listener.onPeersChanged()
    }

    /** Sends one of our own packets. Works without any phone nearby: it leaves at the next meeting. */
    fun publish(packet: Packet) {
        if (store.add(packet, own = true)) spread(packet, except = null)
    }

    /** Tells the phones next to us that this one is shaking. */
    fun shaking() {
        for (peer in peers.values.toList()) if (peer.node != null) peer.link.send(Frame.encode(Frame.SHAKE))
    }

    /** Passes on a packet that came from the server instead of from a nearby phone. */
    fun inject(packet: Packet) {
        if (!store.has(packet.id) && listener.accept(packet) && store.add(packet, own = false)) {
            listener.onPacket(packet)
            spread(packet, except = null)
        }
    }

    private fun handle(peer: Peer, type: Byte, payload: ByteArray) {
        if (peers[peer.link.id] !== peer) return // dropped while this chunk was being read
        if (peer.node == null && type != Frame.HELLO) return drop(peer, "selamlaşma yok")
        when (type) {
            Frame.HELLO -> hello(peer, payload)
            Frame.HAVE -> {
                if (payload.size % MessageId.SIZE != 0) return drop(peer, "bozuk liste")
                for (i in payload.indices step MessageId.SIZE) {
                    if (peer.known.size < MAX_KNOWN) {
                        peer.known.add(MessageId(payload.copyOfRange(i, i + MessageId.SIZE)))
                    }
                }
            }
            Frame.HAVE_END -> {
                peer.synced = true
                val missing = store.waiting(now() - LIFETIME_MS, MAX_OFFERED).filter { it.id !in peer.known }
                missing.forEach { sendTo(peer, it) }
                listener.log("${short(peer.node)} ile eşitlendi, ${missing.size} mesaj gönderiliyor")
            }
            Frame.MESSAGE -> message(peer, payload)
            Frame.SHAKE -> listener.onShake(peer.node!!)
            else -> Unit // newer versions may add frames; ignore what we don't know
        }
    }

    private fun hello(peer: Peer, payload: ByteArray) {
        if (peer.node != null) return
        if (payload.size < 9 || payload[0] != PROTOCOL) return drop(peer, "farklı sürüm")
        val node = payload.copyOfRange(1, 9).toHex()
        if (node == nodeId) return drop(peer, "kendimiz")
        peer.node = node
        // Both phones may connect to each other at the same time. Keep the connection opened by the
        // phone with the larger id; both sides reach the same decision.
        val twin = peers.values.firstOrNull { it !== peer && it.node == node }
        if (twin != null) {
            val keepOutgoing = nodeId > node
            val loser = if (peer.link.outgoing == keepOutgoing) twin else peer
            drop(loser, "ikinci bağlantı")
        }
        listener.onPeersChanged()
    }

    private fun message(peer: Peer, payload: ByteArray) {
        val incoming = Packet.decode(payload) ?: return drop(peer, "bozuk mesaj")
        if (tooFast(peer)) return drop(peer, "çok fazla mesaj")
        peer.known.add(incoming.id)
        val age = now() - incoming.createdAt
        if (age > LIFETIME_MS || age < -CLOCK_SKEW_MS) return
        if (store.has(incoming.id) || !listener.accept(incoming)) return
        val packet = incoming.forwarded()
        if (!store.add(packet, own = false)) return
        listener.onPacket(packet)
        spread(packet, except = peer)
    }

    /** One phone must not fill everybody's memory. A normal first meeting stays below the limit. */
    private fun tooFast(peer: Peer): Boolean {
        val t = now()
        if (t - peer.windowStart !in 0..WINDOW_MS) {
            peer.windowStart = t
            peer.windowCount = 0
        }
        return ++peer.windowCount > MAX_PER_WINDOW
    }

    private fun spread(packet: Packet, except: Peer?) {
        for (peer in peers.values.toList()) {
            // A phone that hasn't sent its list yet gets the packet during its first sync.
            if (peer !== except && peer.synced && packet.id !in peer.known) sendTo(peer, packet)
        }
    }

    private fun sendTo(peer: Peer, packet: Packet) {
        peer.known.add(packet.id)
        peer.link.send(Frame.encode(Frame.MESSAGE, packet.encode()))
    }

    private fun drop(peer: Peer, reason: String) {
        if (peers.remove(peer.link.id) == null) return
        listener.log("${short(peer.node)} bağlantısı kapatıldı: $reason")
        peer.link.close(reason)
        listener.onPeersChanged()
    }

    companion object {
        const val PROTOCOL: Byte = 1

        /** Messages are passed on for three days after they were written. */
        const val LIFETIME_MS = 72L * 60 * 60 * 1000

        /** How far ahead another phone's clock may be. */
        const val CLOCK_SKEW_MS = 24L * 60 * 60 * 1000
        const val MAX_OFFERED = 1000
        const val MAX_KNOWN = 20_000
        const val IDS_PER_FRAME = 64
        const val WINDOW_MS = 10L * 60 * 1000
        const val MAX_PER_WINDOW = 1500

        fun short(node: String?) = node?.take(4) ?: "?"
    }
}
