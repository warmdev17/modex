package dev.modex

import org.json.JSONObject

internal data class ModelChoice(val model: String = "", val effort: String = "") {
    fun toJson() = JSONObject().put("model", model).put("effort", effort)
}
internal fun ambiguousOpenCodeModel(model: String, models: List<ModelOption>): Boolean =
    model.isNotBlank() && '/' !in model &&
        models.count { it.model.substringAfter('/', "") == model } > 1

internal fun readModelChoice(data: JSONObject?): ModelChoice? = data?.let {
    val model = it.optString("model"); val effort = it.optString("effort")
    if (model.isBlank() || !validModelId(model) || !validEffort(effort)) null else ModelChoice(model, effort)
}
internal fun modelChoicesJson(choices: Map<String,ModelChoice>) = JSONObject().apply { choices.forEach { (id, choice) -> put(id, choice.toJson()) } }
internal fun readModelChoices(data: JSONObject?): Map<String,ModelChoice> = data?.keys()?.asSequence()?.mapNotNull { id -> readModelChoice(data.optJSONObject(id))?.let { id to it } }?.toMap().orEmpty()
internal fun readDefaultModelsPref(raw: String?): Map<String, ModelChoice> {
    if (raw.isNullOrBlank()) return emptyMap()
    return runCatching { readModelChoices(JSONObject(raw)) }
        .getOrDefault(emptyMap())
        .entries
        .mapNotNull { (k, v) ->
            val cleanKey = k.trim().lowercase()
            if (validRuntimeId(cleanKey) && v.model.isNotBlank()) cleanKey to v else null
        }
        .toMap()
}

internal fun resolvePreferredModelForAgent(
    explicit: ModelChoice?,
    savedDefault: ModelChoice?,
    hostChoice: ModelChoice?,
    models: List<ModelOption>,
    allowCustom: Boolean = false,
): ModelChoice {
    fun usable(choice: ModelChoice?): Boolean {
        val m = choice?.model?.trim().orEmpty()
        if (m.isBlank() || !validModelId(m)) return false
        return models.isEmpty() || allowCustom || models.any { it.model == m }
    }
    val pickedFromExplicit = usable(explicit)
    val modelId = when {
        pickedFromExplicit -> explicit!!.model.trim()
        usable(savedDefault) -> savedDefault!!.model.trim()
        usable(hostChoice) && (models.isEmpty() || models.any { it.model == hostChoice!!.model.trim() }) -> hostChoice!!.model.trim()
        else -> models.firstOrNull { it.isDefault }?.model ?: models.firstOrNull()?.model.orEmpty()
    }
    if (modelId.isBlank()) return ModelChoice()
    val modelMeta = models.firstOrNull { it.model == modelId }
    val validEfforts = modelMeta?.efforts.orEmpty()
    fun effortAllowed(eff: String): Boolean {
        val clean = eff.trim()
        if (clean.isBlank() || !validEffort(clean)) return false
        return validEfforts.isEmpty() || validEfforts.any { it.first == clean }
    }
    val effort = when {
        pickedFromExplicit && explicit!!.model.trim() == modelId && effortAllowed(explicit.effort) -> explicit.effort.trim()
        savedDefault?.model?.trim() == modelId && effortAllowed(savedDefault.effort) -> savedDefault.effort.trim()
        hostChoice?.model?.trim() == modelId && effortAllowed(hostChoice.effort) -> hostChoice.effort.trim()
        modelMeta?.defaultEffort?.isNotBlank() == true -> modelMeta.defaultEffort
        else -> validEfforts.firstOrNull()?.first.orEmpty()
    }
    return ModelChoice(modelId, effort)
}

internal fun resolveModelChoice(saved: ModelChoice?, reported: ModelChoice?, host: ModelChoice, models: List<ModelOption>): ModelChoice {
    val choice = saved ?: reported?.takeIf { it.model.isNotBlank() } ?: host
    if (choice.effort.isNotBlank()) return choice
    val effort = if (choice.model == host.model && host.effort.isNotBlank()) host.effort else models.firstOrNull { it.model == choice.model }?.defaultEffort.orEmpty()
    return choice.copy(effort = effort)
}
