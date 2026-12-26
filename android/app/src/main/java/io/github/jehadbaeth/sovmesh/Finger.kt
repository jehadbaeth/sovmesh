package io.github.jehadbaeth.sovmesh

import android.annotation.SuppressLint
import android.app.Activity
import android.content.Context
import android.content.pm.PackageManager
import android.hardware.biometrics.BiometricManager
import android.hardware.biometrics.BiometricPrompt
import android.os.Build
import android.os.CancellationSignal
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.Base64
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import java.security.KeyStore
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

/**
 * The PIN of the mesh behind the fingerprint. It is encrypted with a key that the
 * phone's secure hardware uses only right after a finger, and that is lost when
 * somebody adds another finger.
 */
class Finger(private val activity: Activity) : PinKeeper {
    private val store = activity.getSharedPreferences("finger", Context.MODE_PRIVATE)
    private var stored by mutableStateOf(store.contains("pin"))
    override val has get() = stored

    override val possible: Boolean by lazy {
        when {
            Build.VERSION.SDK_INT >= 30 -> activity.getSystemService(BiometricManager::class.java).canAuthenticate(BiometricManager.Authenticators.BIOMETRIC_STRONG) == BiometricManager.BIOMETRIC_SUCCESS
            Build.VERSION.SDK_INT == 29 -> @Suppress("DEPRECATION") (activity.getSystemService(BiometricManager::class.java).canAuthenticate() == BiometricManager.BIOMETRIC_SUCCESS)
            else -> false
        }
    }

    private fun key(new: Boolean): SecretKey? {
        val ks = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }
        if (!new) return ks.getKey(KEY, null) as SecretKey?
        return KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, "AndroidKeyStore").apply {
            init(
                KeyGenParameterSpec.Builder(KEY, KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
                    .setBlockModes(KeyProperties.BLOCK_MODE_GCM).setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                    .setUserAuthenticationRequired(true).setInvalidatedByBiometricEnrollment(true).build(),
            )
        }.generateKey()
    }

    @SuppressLint("NewApi") // possible is false before Android 10
    private fun ask(cipher: Cipher, title: Int, done: (Cipher?) -> Unit) {
        val b = BiometricPrompt.Builder(activity).setTitle(activity.getString(title))
            .setNegativeButton(activity.getString(R.string.cancel), activity.mainExecutor) { _, _ -> done(null) }
        if (Build.VERSION.SDK_INT >= 30) b.setAllowedAuthenticators(BiometricManager.Authenticators.BIOMETRIC_STRONG)
        b.build().authenticate(BiometricPrompt.CryptoObject(cipher), CancellationSignal(), activity.mainExecutor, object : BiometricPrompt.AuthenticationCallback() {
            override fun onAuthenticationSucceeded(r: BiometricPrompt.AuthenticationResult) = done(r.cryptoObject?.cipher)
            override fun onAuthenticationError(code: Int, text: CharSequence) {
                Engine.get(activity).note("finger", "error $code")
                done(null)
            }
        })
    }

    override fun read(done: (String?) -> Unit) = try {
        val (iv, data) = store.getString("pin", "")!!.split(" ").map { Base64.decode(it, Base64.NO_WRAP) }
        val c = Cipher.getInstance(KIND).apply { init(Cipher.DECRYPT_MODE, key(false), GCMParameterSpec(128, iv)) }
        ask(c, R.string.finger_use) { ok -> done(ok?.let { runCatching { String(it.doFinal(data)) }.getOrNull() }) }
    } catch (e: Exception) { // another finger was added, so the PIN has to be typed once more
        Engine.get(activity).note("finger", "the key is gone: ${e.javaClass.simpleName}")
        forget()
        done(null)
    }

    override fun save(pin: String, done: () -> Unit) = try {
        val c = Cipher.getInstance(KIND).apply { init(Cipher.ENCRYPT_MODE, key(true)) }
        ask(c, R.string.finger_keep) { ok ->
            if (ok != null) runCatching {
                val data = ok.doFinal(pin.toByteArray())
                store.edit().putString("pin", Base64.encodeToString(ok.iv, Base64.NO_WRAP) + " " + Base64.encodeToString(data, Base64.NO_WRAP)).apply()
                stored = true
            }
            done()
        }
    } catch (e: Exception) {
        Engine.get(activity).note("finger", "not kept: $e")
        done()
    }

    override fun forget() {
        store.edit().clear().apply()
        stored = false
        runCatching { KeyStore.getInstance("AndroidKeyStore").apply { load(null) }.deleteEntry(KEY) }
    }

    companion object {
        private const val KEY = "pin"
        private const val KIND = "AES/GCM/NoPadding"
        /** After leaving the mesh. */
        fun clear(c: Context) { c.getSharedPreferences("finger", Context.MODE_PRIVATE).edit().clear().apply() }
    }
}
