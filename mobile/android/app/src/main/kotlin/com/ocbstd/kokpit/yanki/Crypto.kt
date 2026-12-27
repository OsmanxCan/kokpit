package com.ocbstd.kokpit.yanki

import java.math.BigInteger
import java.security.GeneralSecurityException
import java.security.KeyFactory
import java.security.KeyPairGenerator
import java.security.MessageDigest
import java.security.PrivateKey
import java.security.PublicKey
import java.security.SecureRandom
import java.security.Signature
import java.security.interfaces.ECPrivateKey
import java.security.interfaces.ECPublicKey
import java.security.spec.ECFieldFp
import java.security.spec.ECGenParameterSpec
import java.security.spec.ECParameterSpec
import java.security.spec.ECPoint
import java.security.spec.ECPrivateKeySpec
import java.security.spec.ECPublicKeySpec
import javax.crypto.Cipher
import javax.crypto.KeyAgreement
import javax.crypto.Mac
import javax.crypto.spec.GCMParameterSpec
import javax.crypto.spec.SecretKeySpec

/**
 * Thin layer over the platform's own cryptography: P-256, ECDSA and AES-256-GCM. These exist on
 * every Android version we support, on iPhone (CryptoKit) and in Go's standard library.
 */
object Crypto {
    const val PUBLIC_KEY = 33
    const val PRIVATE_KEY = 32
    const val TAG = 16
    private const val ZERO: Byte = 0
    private val random = SecureRandom()

    // AlgorithmParameters "EC" needs Android 8, so the curve is read from a throwaway key.
    private val curve: ECParameterSpec = (newPair().public as ECPublicKey).params
    private val p: BigInteger = (curve.curve.field as ECFieldFp).p
    private val sqrtExponent = p.add(BigInteger.ONE).shiftRight(2)

    class KeyPair(val privateRaw: ByteArray, val publicRaw: ByteArray) {
        val privateKey: PrivateKey by lazy {
            KeyFactory.getInstance("EC").generatePrivate(ECPrivateKeySpec(BigInteger(1, privateRaw), curve))
        }
    }

    fun randomBytes(n: Int) = ByteArray(n).also { random.nextBytes(it) }

    private fun newPair() =
        KeyPairGenerator.getInstance("EC").apply { initialize(ECGenParameterSpec("secp256r1")) }.generateKeyPair()

    fun generate(): KeyPair {
        val pair = newPair()
        return KeyPair(
            fixed((pair.private as ECPrivateKey).s),
            compress((pair.public as ECPublicKey).w),
        )
    }

    private fun fixed(n: BigInteger): ByteArray {
        val raw = n.toByteArray()
        return when {
            raw.size == 32 -> raw
            raw.size > 32 -> raw.copyOfRange(raw.size - 32, raw.size)
            else -> ByteArray(32 - raw.size) + raw
        }
    }

    private fun compress(w: ECPoint): ByteArray =
        byteArrayOf(if (w.affineY.testBit(0)) 3 else 2) + fixed(w.affineX)

    /** Null unless the bytes are a real point on the curve. */
    fun publicKey(raw: ByteArray): PublicKey? {
        if (raw.size != PUBLIC_KEY || (raw[0] != 2.toByte() && raw[0] != 3.toByte())) return null
        val x = BigInteger(1, raw.copyOfRange(1, PUBLIC_KEY))
        if (x >= p) return null
        val right = x.pow(3).add(curve.curve.a.multiply(x)).add(curve.curve.b).mod(p)
        var y = right.modPow(sqrtExponent, p)
        if (y.multiply(y).mod(p) != right) return null
        if (y.testBit(0) != (raw[0] == 3.toByte())) y = p.subtract(y)
        return KeyFactory.getInstance("EC").generatePublic(ECPublicKeySpec(ECPoint(x, y), curve))
    }

    fun agree(own: PrivateKey, other: PublicKey): ByteArray =
        KeyAgreement.getInstance("ECDH").run {
            init(own)
            doPhase(other, true)
            generateSecret()
        }

    fun sign(key: PrivateKey, data: ByteArray): ByteArray =
        Signature.getInstance("SHA256withECDSA").run {
            initSign(key)
            update(data)
            sign()
        }

    fun verify(key: PublicKey, data: ByteArray, signature: ByteArray): Boolean = try {
        Signature.getInstance("SHA256withECDSA").run {
            initVerify(key)
            update(data)
            verify(signature)
        }
    } catch (_: GeneralSecurityException) {
        false
    }

    fun sha256(vararg parts: ByteArray): ByteArray =
        MessageDigest.getInstance("SHA-256").run {
            parts.forEach { update(it) }
            digest()
        }

    /** HKDF-SHA256 (RFC 5869) with a single 32-byte output block. */
    fun hkdf(secret: ByteArray, salt: ByteArray, info: ByteArray): ByteArray =
        hmac(hmac(salt, secret), info + 1)

    private fun hmac(key: ByteArray, data: ByteArray): ByteArray =
        Mac.getInstance("HmacSHA256").run {
            init(SecretKeySpec(key, "HmacSHA256"))
            doFinal(data)
        }

    /** Every key is derived for exactly one message, so a constant nonce is safe. */
    fun encrypt(key: ByteArray, header: ByteArray, plain: ByteArray): ByteArray = gcm(Cipher.ENCRYPT_MODE, key, header, plain)

    fun decrypt(key: ByteArray, header: ByteArray, sealed: ByteArray): ByteArray? = try {
        if (sealed.size < TAG) null else gcm(Cipher.DECRYPT_MODE, key, header, sealed)
    } catch (_: GeneralSecurityException) {
        null
    }

    private fun gcm(mode: Int, key: ByteArray, header: ByteArray, data: ByteArray): ByteArray =
        Cipher.getInstance("AES/GCM/NoPadding").run {
            init(mode, SecretKeySpec(key, "AES"), GCMParameterSpec(TAG * 8, ByteArray(12) { ZERO }))
            updateAAD(header)
            doFinal(data)
        }
}

/** The public half of a person: how others check their signature and write to them privately. */
class PublicIdentity(val sign: ByteArray, val agree: ByteArray) {
    /** 16 bytes, hex. Derived from the keys, so nobody can claim someone else's id. */
    val id: String = Crypto.sha256(sign, agree).copyOf(ID).toHex()
    val raw: ByteArray get() = sign + agree

    companion object {
        const val SIZE = Crypto.PUBLIC_KEY * 2
        const val ID = 16

        fun parse(raw: ByteArray): PublicIdentity? {
            if (raw.size != SIZE) return null
            val sign = raw.copyOf(Crypto.PUBLIC_KEY)
            val agree = raw.copyOfRange(Crypto.PUBLIC_KEY, SIZE)
            if (Crypto.publicKey(sign) == null || Crypto.publicKey(agree) == null) return null
            return PublicIdentity(sign, agree)
        }

        /** Thirty digits two people compare to be sure nobody sits between them. Same on both phones. */
        fun safetyCode(a: PublicIdentity, b: PublicIdentity): String {
            val (first, second) = listOf(a, b).sortedBy { it.id }
            val hash = Crypto.sha256("yanki1 safety".toByteArray(), first.raw, second.raw)
            return (0 until 6).joinToString(" ") { i ->
                val n = hash.copyOfRange(i * 5, i * 5 + 5).fold(0L) { acc, b -> (acc shl 8) or (b.toLong() and 0xff) }
                (n % 100_000).toString().padStart(5, '0')
            }
        }
    }
}

/** This phone's keys. */
class Identity(private val signing: Crypto.KeyPair, private val agreement: Crypto.KeyPair) {
    val public = PublicIdentity(signing.publicRaw, agreement.publicRaw)

    fun sign(data: ByteArray) = Crypto.sign(signing.privateKey, data)
    fun agree(other: ByteArray): ByteArray? = Crypto.publicKey(other)?.let { Crypto.agree(agreement.privateKey, it) }

    fun export(): ByteArray =
        signing.privateRaw + signing.publicRaw + agreement.privateRaw + agreement.publicRaw

    companion object {
        private const val PART = Crypto.PRIVATE_KEY + Crypto.PUBLIC_KEY

        fun create() = Identity(Crypto.generate(), Crypto.generate())

        fun import(raw: ByteArray): Identity {
            require(raw.size == PART * 2)
            fun pair(at: Int) = Crypto.KeyPair(
                raw.copyOfRange(at, at + Crypto.PRIVATE_KEY),
                raw.copyOfRange(at + Crypto.PRIVATE_KEY, at + PART),
            )
            return Identity(pair(0), pair(PART))
        }
    }
}

/** An opened packet: who really wrote it and what. */
class Opened(val sender: PublicIdentity, val content: ByteArray)

/**
 * Signs and encrypts packets.
 *
 * The signature is made over the header and the addressee, so a message can't be replayed to
 * someone else or into another group. In direct and group messages the sender is inside the
 * encrypted part: phones that forward them learn neither the sender nor the addressee.
 */
object Sealer {
    private val OPEN_CONTEXT = ByteArray(16)

    fun open(from: Identity, id: MessageId, createdAt: Long, priority: Byte, content: ByteArray): Packet =
        build(id, createdAt, Packet.OPEN, priority) { header -> signed(from, header, OPEN_CONTEXT, content) }

    fun direct(
        from: Identity, to: PublicIdentity, id: MessageId, createdAt: Long, priority: Byte, content: ByteArray,
        ephemeral: Crypto.KeyPair = Crypto.generate(),
    ): Packet = build(id, createdAt, Packet.DIRECT, priority) { header ->
        val secret = Crypto.agree(ephemeral.privateKey, requireNotNull(Crypto.publicKey(to.agree)))
        val key = directKey(secret, id, ephemeral.publicRaw, to.agree)
        ephemeral.publicRaw + Crypto.encrypt(key, header, signed(from, header, to.id.fromHex(), content))
    }

    fun group(
        from: Identity, groupId: String, groupKey: ByteArray, id: MessageId, createdAt: Long, priority: Byte, content: ByteArray,
    ): Packet = build(id, createdAt, Packet.GROUP, priority) { header ->
        Crypto.encrypt(groupKeyFor(groupKey, id), header, signed(from, header, groupId.fromHex(), content))
    }

    fun openOpen(packet: Packet): Opened? =
        if (packet.kind == Packet.OPEN) verified(packet, OPEN_CONTEXT, packet.payload) else null

    /** Null when the message is not for us, which is the normal case while forwarding. */
    fun openDirect(me: Identity, packet: Packet): Opened? {
        if (packet.kind != Packet.DIRECT || packet.payload.size <= Crypto.PUBLIC_KEY + Crypto.TAG) return null
        val ephemeral = packet.payload.copyOf(Crypto.PUBLIC_KEY)
        val secret = me.agree(ephemeral) ?: return null
        val key = directKey(secret, packet.id, ephemeral, me.public.agree)
        val sealed = packet.payload.copyOfRange(Crypto.PUBLIC_KEY, packet.payload.size)
        val plain = Crypto.decrypt(key, packet.header, sealed) ?: return null
        return verified(packet, me.public.id.fromHex(), plain)
    }

    fun openGroup(groupId: String, groupKey: ByteArray, packet: Packet): Opened? {
        if (packet.kind != Packet.GROUP) return null
        val plain = Crypto.decrypt(groupKeyFor(groupKey, packet.id), packet.header, packet.payload) ?: return null
        return verified(packet, groupId.fromHex(), plain)
    }

    private fun directKey(secret: ByteArray, id: MessageId, ephemeral: ByteArray, recipient: ByteArray) =
        Crypto.hkdf(secret, id.bytes, "yanki1 direct".toByteArray() + ephemeral + recipient)

    private fun groupKeyFor(groupKey: ByteArray, id: MessageId) =
        Crypto.hkdf(groupKey, id.bytes, "yanki1 group".toByteArray())

    private fun build(id: MessageId, createdAt: Long, kind: Byte, priority: Byte, payload: (ByteArray) -> ByteArray): Packet {
        val header = Packet(id, createdAt, kind, priority, ByteArray(0)).header
        return Packet(id, createdAt, kind, priority, payload(header))
    }

    /** sign key (33) | agreement key (33) | signature length (1) | signature | content */
    private fun signed(from: Identity, header: ByteArray, context: ByteArray, content: ByteArray): ByteArray {
        val signature = from.sign(toSign(header, context, from.public.raw, content))
        return from.public.raw + signature.size.toByte() + signature + content
    }

    private fun verified(packet: Packet, context: ByteArray, block: ByteArray): Opened? {
        val keys = PublicIdentity.SIZE
        if (block.size < keys + 1) return null
        val sender = PublicIdentity.parse(block.copyOf(keys)) ?: return null
        val length = block[keys].toInt() and 0xff
        if (length == 0 || block.size <= keys + 1 + length) return null
        val signature = block.copyOfRange(keys + 1, keys + 1 + length)
        val content = block.copyOfRange(keys + 1 + length, block.size)
        val key = Crypto.publicKey(sender.sign) ?: return null
        if (!Crypto.verify(key, toSign(packet.header, context, sender.raw, content), signature)) return null
        return Opened(sender, content)
    }

    private fun toSign(header: ByteArray, context: ByteArray, sender: ByteArray, content: ByteArray) =
        "yanki1 sign".toByteArray() + header + context + sender + content
}
