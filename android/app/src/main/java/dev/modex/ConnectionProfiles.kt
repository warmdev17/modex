package dev.modex

import org.json.JSONArray
import org.json.JSONObject

internal data class HostProfile(
    val id: String,
    val name: String,
    val cloudManaged: Boolean = false,
)
internal fun connectionProfiles(data: JSONObject?, legacy: Boolean): List<HostProfile> {
    if (data == null) return if (legacy) listOf(HostProfile("host", "My computer")) else emptyList()
    val list = data.getJSONArray("hosts")
    val profiles = (0 until list.length()).map { index ->
        val item = list.getJSONObject(index)
        val id = item.getString("id")
        require(id == "host" || id.matches(Regex("[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}")))
        val name = item.getString("name")
        require(name.isNotBlank() && name.length <= 253 && name.none { it.isISOControl() })
        HostProfile(id, name, cloudManaged = item.optBoolean("cloud_managed", false))
    }
    require(profiles.map { it.id }.distinct().size == profiles.size)
    return profiles
}
internal fun profilesJson(profiles: List<HostProfile>): JSONObject = JSONObject().put("hosts", JSONArray().apply {
    profiles.forEach {
        val obj = JSONObject().put("id", it.id).put("name", it.name)
        if (it.cloudManaged) obj.put("cloud_managed", true)
        put(obj)
    }
})
internal fun shouldRevokeProfileOnCloudSignOut(
    profile: HostProfile,
    connection: Connection?,
    serverUrl: String,
    linkedHostIds: Set<String>,
    revokedToken: String,
): Boolean {
    if (profile.cloudManaged) return true
    if (connection == null || connection.mode != ConnectionMode.RELAY) return false
    if (revokedToken.isNotBlank() && connection.relayToken == revokedToken) return true
    val normalizedServer = normalizeCloudServerUrl(serverUrl)
    return normalizedServer.isNotBlank() &&
        connection.relayHostId.isNotBlank() &&
        connection.relayHostId in linkedHostIds &&
        normalizeCloudServerUrl(connection.relayUrl) == normalizedServer
}
internal fun shouldRevokeProfileOnCloudHostUnlink(
    connection: Connection?,
    serverUrl: String,
    hostId: String,
): Boolean {
    if (hostId.isBlank() || connection == null || connection.mode != ConnectionMode.RELAY) return false
    val normalizedServer = normalizeCloudServerUrl(serverUrl)
    return normalizedServer.isNotBlank() &&
        connection.relayHostId == hostId &&
        normalizeCloudServerUrl(connection.relayUrl) == normalizedServer
}
internal fun keepConnectionService(states: List<Pair<Boolean, Boolean>>) = states.any { it.first || it.second }
