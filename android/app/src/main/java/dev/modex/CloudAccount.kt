package dev.modex

import java.io.IOException
import java.net.HttpURLConnection
import java.net.URI
import java.net.URL
import java.net.URLEncoder
import java.nio.charset.StandardCharsets
import java.security.SecureRandom
import java.util.Base64
import org.bouncycastle.crypto.generators.Ed25519KeyPairGenerator
import org.bouncycastle.crypto.params.Ed25519KeyGenerationParameters
import org.bouncycastle.crypto.util.OpenSSHPrivateKeyUtil
import org.bouncycastle.crypto.util.OpenSSHPublicKeyUtil
import org.json.JSONArray
import org.json.JSONObject

private const val MAX_CACHED_CLOUD_HOSTS = 128

internal data class CloudAccountProfile(
    val ownerId: String,
    val email: String,
    val displayName: String,
    val hostsCount: Int = 0,
    val sshKeysCount: Int = 0,
) {
    fun toJson(): JSONObject = JSONObject()
        .put("owner_id", ownerId)
        .put("email", email)
        .put("display_name", displayName)
        .put("hosts_count", hostsCount)
        .put("ssh_keys_count", sshKeysCount)
}

internal data class CloudHostInfo(
    val hostId: String,
    val name: String,
    val kind: String,
    val online: Boolean,
    val homePop: String = "",
    val sshUser: String = "",
    val sshHostPin: String = "",
    val stateDir: String = "",
    val lastSeen: String = "",
) {
    fun toJson(): JSONObject = JSONObject()
        .put("host_id", hostId)
        .put("name", name)
        .put("kind", kind)
        .put("online", online)
        .put("home_pop", homePop)
        .put("ssh_user", sshUser)
        .put("ssh_host_pin", sshHostPin)
        .put("state_dir", stateDir)
        .put("last_seen", lastSeen)
}

internal fun writeCachedCloudHosts(hosts: List<CloudHostInfo>): JSONArray {
    val array = JSONArray()
    val seen = LinkedHashSet<String>()
    for (host in hosts) {
        if (array.length() >= MAX_CACHED_CLOUD_HOSTS) break
        val id = host.hostId.trim()
        if (id.isEmpty() || !seen.add(id)) continue
        array.put(host.copy(hostId = id, online = false).toJson())
    }
    return array
}

internal fun readCachedCloudHosts(raw: JSONArray?): List<CloudHostInfo> {
    if (raw == null) return emptyList()
    val result = mutableListOf<CloudHostInfo>()
    val seen = LinkedHashSet<String>()
    for (i in 0 until raw.length()) {
        if (result.size >= MAX_CACHED_CLOUD_HOSTS) break
        val obj = raw.optJSONObject(i) ?: continue
        val parsed = readCloudHostInfo(obj) ?: continue
        if (!seen.add(parsed.hostId)) continue
        result += parsed.copy(online = false)
    }
    return result
}

internal data class CloudAuthProviders(
    val password: Boolean = true,
    val passwordRegistration: Boolean = true,
    val google: Boolean = false,
    val github: Boolean = false,
    val registrationOpen: Boolean = true,
)

internal data class CloudSshKeyInfo(
    val id: String,
    val label: String,
    val fingerprint: String,
    val createdAt: String = "",
)

internal fun readCloudSshKeyInfo(json: JSONObject): CloudSshKeyInfo? {
    val id = json.optString("id").trim()
    if (id.isEmpty()) return null
    return CloudSshKeyInfo(
        id = id,
        label = json.optString("label").ifBlank { "Device key" },
        fingerprint = json.optString("fingerprint").trim(),
        createdAt = json.optString("created_at").trim(),
    )
}

internal fun staleAuthorizedSshKeys(
    keys: List<CloudSshKeyInfo>,
    currentKeyId: String,
    currentFingerprint: String = "",
): List<CloudSshKeyInfo> {
    val cleanId = currentKeyId.trim()
    val cleanFp = currentFingerprint.trim()
    return keys.filter { key ->
        val matchesId = cleanId.isNotEmpty() && key.id == cleanId
        val matchesFp = cleanFp.isNotEmpty() && key.fingerprint == cleanFp
        !matchesId && !matchesFp
    }
}

internal data class CloudSession(
    val serverUrl: String,
    val token: String,
    val profile: CloudAccountProfile,
    val deviceKeyId: String = "",
    val deviceKeyFingerprint: String = "",
) {
    fun toJson(): JSONObject = JSONObject()
        .put("server_url", serverUrl)
        .put("token", token)
        .put("profile", profile.toJson())
        .put("device_key_id", deviceKeyId)
        .put("device_key_fingerprint", deviceKeyFingerprint)
}

internal data class GeneratedSshKey(
    val privateKeyPem: ByteArray,
    val publicKeyLine: String,
    val fingerprint: String,
)

internal fun readCloudAccountProfile(json: JSONObject): CloudAccountProfile {
    val email = json.optString("email")
    val ownerId = json.optString("owner_id")
    val display = json.optString("display_name").ifBlank { email.substringBefore('@').ifBlank { ownerId } }
    return CloudAccountProfile(
        ownerId = ownerId,
        email = email,
        displayName = display,
        hostsCount = json.optInt("hosts_count", 0).coerceAtLeast(0),
        sshKeysCount = json.optInt("ssh_keys_count", 0).coerceAtLeast(0),
    )
}

internal fun readCloudHostInfo(json: JSONObject): CloudHostInfo? {
    val id = json.optString("host_id").trim()
    if (id.isEmpty()) return null
    return CloudHostInfo(
        hostId = id,
        name = json.optString("name").ifBlank { id },
        kind = json.optString("kind", "relay_host"),
        online = json.optBoolean("online", false),
        homePop = json.optString("home_pop"),
        sshUser = json.optString("ssh_user"),
        sshHostPin = json.optString("ssh_host_pin"),
        stateDir = json.optString("state_dir"),
        lastSeen = json.optString("last_seen"),
    )
}

internal fun readCloudAuthProviders(json: JSONObject): CloudAuthProviders {
    val password = json.optBoolean("password", true)
    val registrationOpen = json.optBoolean("registration_open", true)
    return CloudAuthProviders(
        password = password,
        passwordRegistration = json.optBoolean("password_registration", password && registrationOpen),
        google = json.optBoolean("google", false),
        github = json.optBoolean("github", false),
        registrationOpen = registrationOpen,
    )
}

internal fun readCloudSession(json: JSONObject): CloudSession? {
    val serverUrl = json.optString("server_url").trim()
    val token = json.optString("token").trim()
    val profileObj = json.optJSONObject("profile") ?: return null
    if (serverUrl.isEmpty() || token.isEmpty()) return null
    return CloudSession(
        serverUrl = serverUrl,
        token = token,
        profile = readCloudAccountProfile(profileObj),
        deviceKeyId = json.optString("device_key_id"),
        deviceKeyFingerprint = json.optString("device_key_fingerprint"),
    )
}

internal fun generateDeviceEd25519Key(comment: String = "modex-android"): GeneratedSshKey {
    val gen = Ed25519KeyPairGenerator()
    gen.init(Ed25519KeyGenerationParameters(SecureRandom()))
    val pair = gen.generateKeyPair()
    val privBlob = OpenSSHPrivateKeyUtil.encodePrivateKey(pair.private)
    val pemBody = Base64.getMimeEncoder(70, byteArrayOf('\n'.code.toByte())).encodeToString(privBlob)
    val pem = "-----BEGIN OPENSSH PRIVATE KEY-----\n$pemBody\n-----END OPENSSH PRIVATE KEY-----\n"
    val pubBlob = OpenSSHPublicKeyUtil.encodePublicKey(pair.public)
    val pubB64 = Base64.getEncoder().encodeToString(pubBlob)
    val cleanComment = comment.trim().ifEmpty { "modex-android" }
    return GeneratedSshKey(pem.toByteArray(StandardCharsets.UTF_8), "ssh-ed25519 $pubB64 $cleanComment", fingerprint(pubBlob))
}

internal fun normalizeCloudServerUrl(raw: String): String {
    val trimmed = raw.trim().trimEnd('/')
    if (trimmed.isEmpty()) return ""
    val withScheme = if ("://" in trimmed) trimmed else "https://$trimmed"
    return withScheme.trimEnd('/')
}

internal fun validCloudServerUrl(raw: String): Boolean {
    val normalized = normalizeCloudServerUrl(raw)
    if (normalized.isEmpty() || normalized.length > 512 || normalized.any { it.isWhitespace() || it.isISOControl() }) return false
    return try {
        val uri = URI(normalized)
        val host = uri.host.orEmpty()
        if (host.isBlank()) return false
        when (uri.scheme?.lowercase()) {
            "https" -> true
            "http" -> isLoopbackHost(host)
            else -> false
        }
    } catch (_: Exception) {
        false
    }
}

internal class CloudApiException(val status: Int, message: String) : IOException(message)

internal fun formatCloudError(
    err: Throwable?,
    networkStatus: DeviceNetworkStatus,
    fallback: String,
): String {
    if (err is CloudApiException && err.status in 400..599) {
        return err.message?.takeIf { it.isNotBlank() } ?: fallback
    }
    when (networkStatus) {
        DeviceNetworkStatus.NO_NETWORK ->
            return trNow(
                "No network connection. Check Wi-Fi or mobile data.",
                "Không có kết nối mạng. Kiểm tra Wi-Fi hoặc dữ liệu di động.",
            )
        DeviceNetworkStatus.CAPTIVE_PORTAL ->
            return trNow(
                "Network requires sign-in or your mobile data plan is out of data.",
                "Mạng yêu cầu đăng nhập hoặc gói cước 4G/5G đã hết dung lượng.",
            )
        DeviceNetworkStatus.NO_INTERNET ->
            return trNow(
                "No internet access. Check your mobile data plan or Wi-Fi.",
                "Không có truy cập Internet. Kiểm tra gói cước 4G/5G hoặc Wi-Fi.",
            )
        DeviceNetworkStatus.ONLINE -> Unit
    }
    if (err == null) return fallback
    val chain = generateSequence(err) { it.cause }.take(12).toList()
    if (chain.any { it is java.net.SocketTimeoutException || "timed out" in it.message.orEmpty().lowercase() }) {
        return trNow(
            "Modex Cloud took too long to respond. Check your internet and try again.",
            "Modex Cloud phản hồi quá lâu. Kiểm tra kết nối mạng rồi thử lại.",
        )
    }
    if (chain.any {
            it is java.net.UnknownHostException ||
                it is java.net.ConnectException ||
                it is java.net.NoRouteToHostException ||
                it is java.net.SocketException ||
                it is java.io.EOFException
        }
    ) {
        return trNow(
            "Could not reach Modex Cloud. Check your internet connection and try again.",
            "Không thể kết nối tới Modex Cloud. Kiểm tra kết nối Internet rồi thử lại.",
        )
    }
    if (chain.any { it is javax.net.ssl.SSLException }) {
        return trNow(
            "Secure connection to Modex Cloud failed. Check your mobile data plan, Wi-Fi login page, or device clock.",
            "Kết nối bảo mật tới Modex Cloud thất bại. Kiểm tra gói cước 4G/5G, trang đăng nhập Wi-Fi hoặc giờ hệ thống.",
        )
    }
    return fallback
}

internal const val MAX_CLOUD_RESPONSE_BYTES = 256 * 1024

internal fun readBoundedUtf8(stream: java.io.InputStream, maxBytes: Int = MAX_CLOUD_RESPONSE_BYTES): String {
    val out = java.io.ByteArrayOutputStream()
    val buf = ByteArray(8192)
    while (true) {
        val n = stream.read(buf)
        if (n < 0) break
        if (out.size() + n > maxBytes) {
            throw IOException("HTTP response body exceeds limit of $maxBytes bytes")
        }
        out.write(buf, 0, n)
    }
    return out.toString(StandardCharsets.UTF_8.name())
}

internal data class PendingOAuthState(
    val serverUrl: String,
    val nonce: String,
    val expiresAtMs: Long,
) {
    fun toJson(): JSONObject = JSONObject()
        .put("server_url", serverUrl)
        .put("nonce", nonce)
        .put("expires_at_ms", expiresAtMs)
}

internal fun readPendingOAuthState(json: JSONObject?): PendingOAuthState? {
    if (json == null) return null
    val serverUrl = normalizeCloudServerUrl(json.optString("server_url"))
    val nonce = json.optString("nonce").trim()
    val expiresAtMs = json.optLong("expires_at_ms", 0L)
    if (serverUrl.isBlank() || !validCloudServerUrl(serverUrl) || nonce.length < 16 || expiresAtMs <= 0L) return null
    return PendingOAuthState(serverUrl, nonce, expiresAtMs)
}

internal fun buildOAuthStartUrl(baseUrl: String, provider: String, clientState: String): String {
    val cleanBase = normalizeCloudServerUrl(baseUrl)
    val encodedState = java.net.URLEncoder.encode(clientState, StandardCharsets.UTF_8.name())
    return "$cleanBase/v1/auth/oauth/$provider/start?mobile=1&client_state=$encodedState"
}

internal fun generateOAuthClientState(): String {
    val bytes = ByteArray(24)
    java.security.SecureRandom().nextBytes(bytes)
    return bytes.joinToString("") { "%02x".format(it) }
}

internal fun verifyPendingOAuthCallback(
    pending: PendingOAuthState?,
    hasActiveSession: Boolean,
    returnedClientState: String,
    nowMs: Long = System.currentTimeMillis(),
): String? {
    if (hasActiveSession || pending == null || nowMs > pending.expiresAtMs) return null
    if (!validCloudServerUrl(pending.serverUrl)) return null
    val returned = returnedClientState.trim()
    if (returned.isNotEmpty()) {
        val ok = java.security.MessageDigest.isEqual(
            returned.toByteArray(StandardCharsets.UTF_8),
            pending.nonce.toByteArray(StandardCharsets.UTF_8),
        )
        if (!ok) return null
    }
    return pending.serverUrl
}

internal object CloudApiClient {
    private fun requestJson(
        method: String,
        serverUrl: String,
        path: String,
        token: String = "",
        body: JSONObject? = null,
        timeoutMs: Int = 12_000,
    ): JSONObject {
        val base = normalizeCloudServerUrl(serverUrl)
        require(validCloudServerUrl(base)) { "Enter a valid https:// Modex Cloud URL." }
        val conn = (URL(base + path).openConnection() as HttpURLConnection).apply {
            requestMethod = method
            instanceFollowRedirects = false
            connectTimeout = timeoutMs
            readTimeout = timeoutMs
            useCaches = false
            setRequestProperty("Accept", "application/json")
            if (token.isNotBlank()) setRequestProperty("Authorization", "Bearer $token")
            if (body != null) {
                doOutput = true
                setRequestProperty("Content-Type", "application/json; charset=utf-8")
            }
        }
        try {
            if (body != null) {
                val bytes = body.toString().toByteArray(StandardCharsets.UTF_8)
                conn.outputStream.use { it.write(bytes) }
            }
            val code = conn.responseCode
            if (code in 300..399) {
                throw CloudApiException(code, "Modex Cloud returned an unexpected redirect (HTTP $code).")
            }
            val stream = if (code in 200..299) conn.inputStream else (conn.errorStream ?: conn.inputStream)
            val text = stream?.use { readBoundedUtf8(it, MAX_CLOUD_RESPONSE_BYTES) }.orEmpty()
            val parsed = runCatching { if (text.isBlank()) JSONObject() else JSONObject(text) }.getOrNull()
            if (code !in 200..299) {
                val msg = parsed?.optString("error").orEmpty().ifBlank { "Modex Cloud returned HTTP $code." }
                throw CloudApiException(code, msg)
            }
            return parsed ?: throw CloudApiException(code, "Unexpected response from Modex Cloud.")
        } catch (err: CloudApiException) {
            throw err
        } catch (err: java.io.IOException) {
            if (err.message?.contains("exceeds limit", ignoreCase = true) == true) {
                throw CloudApiException(0, "Modex Cloud response exceeded the safety size limit.")
            }
            throw err
        } finally {
            conn.disconnect()
        }
    }

    fun fetchProviders(serverUrl: String): CloudAuthProviders =
        readCloudAuthProviders(requestJson("GET", serverUrl, "/v1/auth/providers"))

    fun login(serverUrl: String, email: String, password: String, deviceLabel: String): Pair<String, CloudAccountProfile> {
        val resp = requestJson(
            "POST", serverUrl, "/v1/auth/login",
            body = JSONObject().put("email", email.trim()).put("password", password).put("device_label", deviceLabel),
        )
        return resp.getString("token") to readCloudAccountProfile(resp.getJSONObject("account"))
    }

    fun register(serverUrl: String, email: String, password: String, displayName: String, deviceLabel: String): Pair<String, CloudAccountProfile> {
        val resp = requestJson(
            "POST", serverUrl, "/v1/auth/register",
            body = JSONObject()
                .put("email", email.trim())
                .put("password", password)
                .put("display_name", displayName.trim())
                .put("device_label", deviceLabel),
        )
        return resp.getString("token") to readCloudAccountProfile(resp.getJSONObject("account"))
    }

    fun exchangeOAuthTicket(serverUrl: String, ticket: String, deviceLabel: String): Pair<String, CloudAccountProfile> {
        val resp = requestJson(
            "POST", serverUrl, "/v1/auth/oauth/exchange",
            body = JSONObject().put("ticket", ticket.trim()).put("device_label", deviceLabel),
        )
        return resp.getString("token") to readCloudAccountProfile(resp.getJSONObject("account"))
    }

    fun logout(serverUrl: String, token: String) {
        runCatching { requestJson("POST", serverUrl, "/v1/auth/logout", token = token, body = JSONObject()) }
    }

    fun fetchAccount(serverUrl: String, token: String): CloudAccountProfile =
        readCloudAccountProfile(requestJson("GET", serverUrl, "/v1/account/me", token = token))

    fun fetchSshKeys(serverUrl: String, token: String): List<CloudSshKeyInfo> {
        val resp = requestJson("GET", serverUrl, "/v1/account/ssh-keys", token = token)
        val arr = resp.optJSONArray("keys") ?: return emptyList()
        return (0 until arr.length()).mapNotNull { i -> arr.optJSONObject(i)?.let(::readCloudSshKeyInfo) }
    }

    fun uploadSshKey(serverUrl: String, token: String, label: String, publicKey: String): Pair<String, String> {
        val resp = requestJson(
            "POST", serverUrl, "/v1/account/ssh-keys", token = token,
            body = JSONObject().put("label", label).put("public_key", publicKey),
        )
        return resp.getString("id") to resp.getString("fingerprint")
    }

    fun deleteSshKeyChecked(serverUrl: String, token: String, keyId: String) {
        val cleanId = keyId.trim()
        if (cleanId.isEmpty()) return
        val encoded = URLEncoder.encode(cleanId, "UTF-8")
        try {
            requestJson("DELETE", serverUrl, "/v1/account/ssh-keys/$encoded", token = token)
        } catch (err: CloudApiException) {
            if (err.status == 404) return
            throw err
        }
    }

    fun deleteSshKey(serverUrl: String, token: String, keyId: String): Boolean {
        val cleanId = keyId.trim()
        if (cleanId.isEmpty()) return true
        for (attempt in 0..1) {
            val retryable = try {
                deleteSshKeyChecked(serverUrl, token, cleanId)
                return true
            } catch (err: CloudApiException) {
                err.status == 0 || err.status >= 500
            } catch (_: IOException) {
                true
            }
            if (!retryable || attempt == 1) return false
            try {
                Thread.sleep(250L)
            } catch (_: InterruptedException) {
                Thread.currentThread().interrupt()
                return false
            }
        }
        return false
    }

    fun fetchHosts(serverUrl: String, token: String): List<CloudHostInfo> {
        val resp = requestJson("GET", serverUrl, "/v1/hosts", token = token)
        val arr = resp.optJSONArray("hosts") ?: return emptyList()
        return (0 until arr.length()).mapNotNull { i -> arr.optJSONObject(i)?.let(::readCloudHostInfo) }
    }

    fun unlinkHost(serverUrl: String, token: String, hostId: String) {
        val encoded = URLEncoder.encode(hostId, "UTF-8")
        requestJson("DELETE", serverUrl, "/v1/hosts/$encoded", token = token)
    }
}
