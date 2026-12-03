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
import org.json.JSONObject

internal data class CloudSubscription(
    val tier: String,
    val status: String,
    val maxConcurrentAgents: Int,
    val multiAgentOrchestration: Boolean,
    val managedCloudHosts: Boolean,
) {
    fun toJson(): JSONObject = JSONObject()
        .put("tier", tier)
        .put("status", status)
        .put("max_concurrent_agents", maxConcurrentAgents)
        .put("multi_agent_orchestration", multiAgentOrchestration)
        .put("managed_cloud_hosts", managedCloudHosts)
}

internal data class CloudAccountProfile(
    val ownerId: String,
    val email: String,
    val displayName: String,
    val plan: String,
    val subscription: CloudSubscription,
    val hostsCount: Int = 0,
    val sshKeysCount: Int = 0,
) {
    fun toJson(): JSONObject = JSONObject()
        .put("owner_id", ownerId)
        .put("email", email)
        .put("display_name", displayName)
        .put("plan", plan)
        .put("subscription", subscription.toJson())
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
)

internal data class CloudAuthProviders(
    val password: Boolean = true,
    val google: Boolean = false,
    val github: Boolean = false,
    val registrationOpen: Boolean = true,
)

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

internal data class PlanTierSpec(
    val id: String,
    val name: String,
    val tagline: String,
    val highlights: List<String>,
)

internal val MODEX_PLAN_TIERS: List<PlanTierSpec> = listOf(
    PlanTierSpec(
        id = "basic",
        name = "Modex Basic",
        tagline = "Personal remote coding on your computers",
        highlights = listOf(
            "Any ready installed agent (Codex, OpenCode, Antigravity)",
            "1 concurrently running agent",
            "End-to-end encrypted Modex Cloud Relay",
        ),
    ),
    PlanTierSpec(
        id = "plus",
        name = "Modex Plus",
        tagline = "Parallel independent agent sessions across your hosts",
        highlights = listOf(
            "Any ready installed agent on personal hosts",
            "Up to 5 concurrently running independent agents",
            "Multi-host Cloud Relay with automatic lowest-latency POP",
        ),
    ),
    PlanTierSpec(
        id = "pro",
        name = "Modex Pro",
        tagline = "Multi-agent orchestration & managed cloud environments",
        highlights = listOf(
            "Lead, worker, reviewer & deployer orchestration across providers",
            "Task dependencies, isolated worktrees & unified task view",
            "Modex-managed cloud hosts alongside personal hosts",
        ),
    ),
)

internal fun normalizePlanTier(raw: String): String = when (raw.trim().lowercase()) {
    "plus" -> "plus"
    "pro" -> "pro"
    else -> "basic"
}

internal fun planDisplayName(raw: String): String = when (normalizePlanTier(raw)) {
    "plus" -> "Modex Plus"
    "pro" -> "Modex Pro"
    else -> "Modex Basic"
}

internal fun defaultSubscriptionForTier(tier: String): CloudSubscription = when (normalizePlanTier(tier)) {
    "pro" -> CloudSubscription("pro", "active", 10, multiAgentOrchestration = true, managedCloudHosts = true)
    "plus" -> CloudSubscription("plus", "active", 5, multiAgentOrchestration = false, managedCloudHosts = false)
    else -> CloudSubscription("basic", "active", 1, multiAgentOrchestration = false, managedCloudHosts = false)
}

internal fun readCloudAccountProfile(json: JSONObject): CloudAccountProfile {
    val plan = normalizePlanTier(json.optString("plan"))
    val subJson = json.optJSONObject("subscription")
    val fallback = defaultSubscriptionForTier(plan)
    val subscription = if (subJson != null) {
        CloudSubscription(
            tier = normalizePlanTier(subJson.optString("tier", plan)),
            status = subJson.optString("status", "active").ifBlank { "active" },
            maxConcurrentAgents = subJson.optInt("max_concurrent_agents", fallback.maxConcurrentAgents).coerceAtLeast(1),
            multiAgentOrchestration = subJson.optBoolean("multi_agent_orchestration", fallback.multiAgentOrchestration),
            managedCloudHosts = subJson.optBoolean("managed_cloud_hosts", fallback.managedCloudHosts),
        )
    } else fallback
    val email = json.optString("email")
    val ownerId = json.optString("owner_id")
    val display = json.optString("display_name").ifBlank { email.substringBefore('@').ifBlank { ownerId } }
    return CloudAccountProfile(
        ownerId = ownerId,
        email = email,
        displayName = display,
        plan = plan,
        subscription = subscription,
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

internal fun readCloudAuthProviders(json: JSONObject): CloudAuthProviders = CloudAuthProviders(
    password = json.optBoolean("password", true),
    google = json.optBoolean("google", false),
    github = json.optBoolean("github", false),
    registrationOpen = json.optBoolean("registration_open", true),
)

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

    fun uploadSshKey(serverUrl: String, token: String, label: String, publicKey: String): Pair<String, String> {
        val resp = requestJson(
            "POST", serverUrl, "/v1/account/ssh-keys", token = token,
            body = JSONObject().put("label", label).put("public_key", publicKey),
        )
        return resp.getString("id") to resp.getString("fingerprint")
    }

    fun deleteSshKey(serverUrl: String, token: String, keyId: String) {
        if (keyId.isBlank()) return
        val encoded = URLEncoder.encode(keyId, "UTF-8")
        runCatching { requestJson("DELETE", serverUrl, "/v1/account/ssh-keys/$encoded", token = token) }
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
