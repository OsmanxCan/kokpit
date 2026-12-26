package com.ocbstd.kokpit.yanki

import android.content.SharedPreferences
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import java.security.GeneralSecurityException
import java.security.KeyStore
import java.security.ProviderException
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

/**
 * Small secrets, encrypted with a key that never leaves the Android Keystore.
 *
 * Some phones ship a broken Keystore. There the secrets stay in the app's private storage without
 * that extra layer, because Yankı must still work.
 */
class Secrets(private val prefs: SharedPreferences, private val log: (String) -> Unit) {

    fun save(name: String, value: ByteArray) {
        val sealed = keystore { encrypt(value).takeIf { decrypt(it).contentEquals(value) } }
        prefs.edit().putString(name, if (sealed != null) SEALED + Base64.encode(sealed) else PLAIN + Base64.encode(value)).commit()
    }

    /** Null when there is none, or when the Keystore lost its key. */
    fun load(name: String): ByteArray? {
        val saved = prefs.getString(name, null) ?: return null
        val raw = Base64.decode(saved.substringAfter(':')) ?: return null
        return if (saved.startsWith(PLAIN)) raw else keystore { decrypt(raw) }
    }

    fun remove(name: String) {
        prefs.edit().remove(name).commit()
    }

    private fun keystore(block: () -> ByteArray?): ByteArray? = try {
        block()
    } catch (e: GeneralSecurityException) {
        log("Keystore hatası: ${e.message}")
        null
    } catch (e: ProviderException) {
        log("Keystore hatası: ${e.message}")
        null
    }

    private fun encrypt(data: ByteArray): ByteArray {
        val cipher = Cipher.getInstance(TRANSFORM).apply { init(Cipher.ENCRYPT_MODE, wrappingKey()) }
        return cipher.iv + cipher.doFinal(data)
    }

    private fun decrypt(data: ByteArray): ByteArray =
        Cipher.getInstance(TRANSFORM).run {
            init(Cipher.DECRYPT_MODE, wrappingKey(), GCMParameterSpec(128, data, 0, IV))
            doFinal(data, IV, data.size - IV)
        }

    private fun wrappingKey(): SecretKey {
        val store = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }
        (store.getKey(ALIAS, null) as? SecretKey)?.let { return it }
        val spec = KeyGenParameterSpec.Builder(ALIAS, KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
            .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
            .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
            .setKeySize(256)
            .build()
        return KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, "AndroidKeyStore").apply { init(spec) }.generateKey()
    }

    private companion object {
        const val ALIAS = "yanki"
        const val SEALED = "ks:"
        const val PLAIN = "plain:"
        const val TRANSFORM = "AES/GCM/NoPadding"
        const val IV = 12
    }
}
