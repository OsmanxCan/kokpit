package com.ocbstd.kokpit.yanki

import org.json.JSONArray
import org.json.JSONException
import org.json.JSONObject
import java.io.IOException
import java.net.HttpURLConnection
import java.net.URL

/** The server refused; [message] is its own explanation. */
class ServerException(val code: Int, message: String) : IOException(message)

class Account(
    val url: String, val token: String, val deviceId: String, val userId: String, val username: String,
    val displayName: String, val server: PublicIdentity,
) {
    fun encode(): String = JSONObject().put("url", url).put("token", token).put("deviceId", deviceId).put("userId", userId)
        .put("username", username).put("displayName", displayName).put("server", server.raw.toHex()).toString()

    companion object {
        fun decode(text: String): Account? = try {
            val o = JSONObject(text)
            Account(
                o.getString("url"), o.getString("token"), o.getString("deviceId"), o.getString("userId"),
                o.getString("username"), o.getString("displayName"),
                PublicIdentity.parse(o.getString("server").fromHex())!!,
            )
        } catch (_: RuntimeException) {
            null
        } catch (_: JSONException) {
            null
        }
    }
}

/** Where the last sync ended. */
class SyncState(val cursor: Long = 0, val changed: Long = 0, val carry: Long = 0, val chatsHash: String = "", val notices: Long = 0)

/** A Kokpit notification: a task, a shared file, a server alert. [link] is a page of the panel. */
class Notice(val title: String, val body: String, val link: String, val tag: String, val urgent: Boolean)

class SyncResult(
    val state: SyncState,
    /** Null when unchanged. */
    val chats: List<ServerChat>?,
    val people: Map<String, String>,
    val messages: List<ServerMessage>,
    /** The server is done with these packets. */
    val accepted: List<String>,
    /** Encrypted packets to pass on to phones without internet. */
    val packets: List<Packet>,
    val more: Boolean,
    /** Recent earthquakes. Null when unchanged. */
    val quakes: List<Quake>?,
    val quakesHash: String,
    val notices: List<Notice>,
)

/** Kokpit's mobile API. Blocks; never call it on the main or the mesh thread. */
class ServerApi(private val url: String, private val token: String?) {
    @Volatile
    private var current: HttpURLConnection? = null

    /** Ends a request that is waiting for news, so that something can be sent right away. */
    fun interrupt() {
        current?.disconnect()
    }

    private fun request(method: String, path: String, body: JSONObject?, readMs: Int, headers: (HttpURLConnection) -> Unit = {}): String {
        val c = URL(url + path).openConnection() as HttpURLConnection
        current = c
        try {
            c.requestMethod = method
            c.connectTimeout = 15_000
            c.readTimeout = readMs
            c.instanceFollowRedirects = false // the token must not follow to another address
            c.setRequestProperty("X-Panel", "1")
            c.setRequestProperty("User-Agent", "KokpitMobil")
            if (token != null) c.setRequestProperty("Authorization", "Bearer $token")
            if (body != null) {
                c.doOutput = true
                c.setRequestProperty("Content-Type", "application/json")
                c.outputStream.use { it.write(body.toString().toByteArray()) }
            }
            val code = c.responseCode
            if (code == 200) headers(c)
            if (code == 200) return c.inputStream.use { it.readBytes() }.toString(Charsets.UTF_8)
            val text = c.errorStream?.use { it.readBytes() }?.toString(Charsets.UTF_8).orEmpty()
            val message = try {
                JSONObject(text).getString("error")
            } catch (_: JSONException) {
                if (code in 300..399 || code == 403) {
                    "Sunucunun önünde ayrı bir giriş ekranı var (Cloudflare Access olabilir); uygulama bunu geçemez"
                } else {
                    "Sunucu beklenmeyen yanıt verdi ($code)"
                }
            }
            throw ServerException(code, message)
        } finally {
            current = null
            c.disconnect()
        }
    }

    fun enroll(username: String, password: String, code: String, device: String, identity: PublicIdentity): Account {
        val body = JSONObject().put("username", username).put("password", password).put("code", code)
            .put("device", device).put("identity", identity.raw.toHex())
        try {
            val o = JSONObject(request("POST", "/api/mobile/enroll", body, 30_000))
            val server = PublicIdentity.parse(o.getString("server").fromHex()) ?: throw IOException("Sunucunun kimliği geçersiz")
            return Account(
                url, o.getString("token"), o.getString("deviceId"), o.getString("userId"), o.getString("username"),
                o.optString("displayName").ifEmpty { o.getString("username") }, server,
            )
        } catch (e: ServerException) {
            // Before 1.4.0 the server has no mobile API and answers "not found".
            if (e.code != 404) throw e
            throw ServerException(404, "Sunucuya ulaşıldı ama Kokpit sürümü eski. Panelde Güncellemeler sayfasından 1.4.0 veya üstünü kur.")
        } catch (e: JSONException) {
            throw IOException("Bu adreste Kokpit yok veya sürümü eski", e)
        }
    }

    fun removeDevice(id: String) {
        request("DELETE", "/api/mobile/devices/$id", JSONObject(), 15_000)
    }

    /** Any request of the app's own screens. [body] is JSON. */
    fun call(method: String, path: String, body: String?): String {
        if (!path.startsWith("/api/")) throw IOException("geçersiz adres")
        return request(method, path, if (method == "GET") null else JSONObject(body ?: "{}"), 30_000)
    }

    /** A session for the panel's screens inside the app, as a Set-Cookie header. */
    fun panelSession(admin: Boolean): String {
        var cookie: String? = null
        request("POST", "/api/mobile/session", JSONObject().put("admin", admin), 20_000) { cookie = it.getHeaderField("Set-Cookie") }
        return cookie ?: throw IOException("sunucu oturum vermedi")
    }

    /** [waitSeconds]: how long the server may hold the request when there is nothing new. */
    fun sync(state: SyncState, packets: List<ByteArray>, waitSeconds: Int, quakesHash: String = ""): SyncResult {
        val body = JSONObject().put("cursor", state.cursor).put("changed", state.changed).put("carry", state.carry)
            .put("chatsHash", state.chatsHash).put("quakesHash", quakesHash).put("notices", state.notices).put("wait", waitSeconds)
            .put("packets", JSONArray().also { a -> packets.forEach { a.put(Base64.encode(it)) } })
        try {
            val o = JSONObject(request("POST", "/api/mobile/sync", body, (waitSeconds + 30) * 1000))
            val people = HashMap<String, String>()
            o.optJSONArray("people")?.objects()?.forEach { p ->
                p.getJSONArray("identities").strings().forEach { people[it] = p.getString("userId") }
            }
            return SyncResult(
                SyncState(o.getLong("cursor"), o.getLong("changed"), o.getLong("carry"), o.getString("chatsHash"), o.optLong("lastNotice")),
                o.optJSONArray("chats")?.objects()?.map(::chat), people,
                o.getJSONArray("messages").objects().map(::message),
                o.getJSONArray("accepted").strings(),
                o.getJSONArray("packets").strings().mapNotNull { Base64.decode(it)?.let(Packet::decode) },
                o.getBoolean("more"),
                // Missing on older servers.
                o.optJSONArray("quakes")?.objects()?.map(::quake), o.optString("quakesHash"),
                o.optJSONArray("notices")?.objects()?.map(::notice).orEmpty(),
            )
        } catch (e: JSONException) {
            throw IOException("Sunucunun yanıtı anlaşılamadı", e)
        }
    }

    companion object {
        /** What the user typed, as a usable address. Null when it can't be one. */
        fun cleanUrl(text: String): String? {
            var t = text.trim().trimEnd('/')
            if (!t.contains("://")) t = "https://$t"
            return t.takeIf { Regex("https://[A-Za-z0-9.-]+(:\\d{1,5})?").matches(it) }
        }

        fun chat(o: JSONObject) = ServerChat(
            o.getLong("id"), o.getString("title"), o.getBoolean("direct"),
            o.getJSONArray("members").objects().map { ServerMember(it.getString("id"), it.getString("name")) },
            o.getJSONArray("keys").objects().map {
                ServerKey(it.getString("id"), it.getString("key").fromHex(), it.getBoolean("current"))
            },
        )

        fun encode(c: ServerChat): JSONObject = JSONObject().put("id", c.id).put("title", c.title).put("direct", c.direct)
            .put("members", JSONArray().also { a -> c.members.forEach { a.put(JSONObject().put("id", it.id).put("name", it.name)) } })
            .put(
                "keys",
                JSONArray().also { a ->
                    c.keys.forEach { a.put(JSONObject().put("id", it.groupId).put("key", it.key.toHex()).put("current", it.current)) }
                },
            )

        private fun message(o: JSONObject) = ServerMessage(
            o.getString("clientId"), o.getLong("chatId"), o.getString("authorId"), o.getString("authorName"),
            o.getString("body"), o.optBoolean("system"), o.optBoolean("deleted"), o.optInt("files"), o.getLong("sentAt"),
        )

        private fun notice(o: JSONObject) =
            Notice(o.getString("title"), o.optString("body"), o.optString("link"), o.optString("tag"), o.optBoolean("urgent"))

        private fun quake(o: JSONObject) = Quake(
            o.getString("id"), o.getLong("at"), o.getDouble("magnitude"), o.getDouble("latitude"), o.getDouble("longitude"),
            o.getString("place"),
        )

        private fun JSONArray.objects() = List(length()) { getJSONObject(it) }
        private fun JSONArray.strings() = List(length()) { getString(it) }
    }
}

/** java.util.Base64 needs Android 8 and android.util.Base64 does not exist in tests. */
object Base64 {
    private const val CHARS = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"

    fun encode(data: ByteArray): String = buildString((data.size + 2) / 3 * 4) {
        for (i in data.indices step 3) {
            val n = minOf(3, data.size - i)
            var bits = 0
            for (k in 0 until 3) bits = (bits shl 8) or (if (k < n) data[i + k].toInt() and 0xff else 0)
            for (k in 0 until 4) append(if (k <= n) CHARS[(bits shr (18 - 6 * k)) and 63] else '=')
        }
    }

    fun decode(text: String): ByteArray? {
        if (text.length % 4 != 0) return null
        val clean = text.trimEnd('=')
        if (text.length - clean.length > 2) return null
        val out = ByteArray(clean.length * 6 / 8)
        var bits = 0
        var count = 0
        var at = 0
        for (c in clean) {
            val v = CHARS.indexOf(c)
            if (v < 0) return null
            bits = (bits shl 6) or v
            count += 6
            if (count >= 8) {
                count -= 8
                out[at++] = (bits shr count).toByte()
            }
        }
        return out
    }
}
