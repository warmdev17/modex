package dev.modex

import androidx.compose.foundation.Image
import androidx.compose.foundation.layout.size
import androidx.compose.material3.Icon
import androidx.compose.material3.LocalContentColor
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp

private fun family(pattern: String) = Regex(
    "(?<![\\p{L}\\p{N}])(?:$pattern)[0-9]*(?![\\p{L}\\p{N}])",
    RegexOption.IGNORE_CASE,
)

internal enum class ModelBrand(val mark: Int, val pattern: Regex? = null) {
    Claude(R.drawable.ic_model_claude, family("claude|opus|sonnet|haiku|fable")),
    Gemini(R.drawable.ic_model_gemini, family("gemini")),
    DeepSeek(R.drawable.ic_model_deepseek, family("deepseek")),
    Qwen(R.drawable.ic_model_qwen, family("qwen|qwq")),
    Kimi(R.drawable.ic_model_kimi, family("kimi|moonshot")),
    GLM(R.drawable.ic_model_zhipu, family("glm|chatglm")),
    Llama(R.drawable.ic_model_meta, family("llama")),
    Mistral(R.drawable.ic_model_mistral, family("mistral|mixtral|ministral|devstral|codestral|pixtral|magistral")),
    OpenAI(R.drawable.ic_openai, family("openai|gpt(?:[0-9]+o)?|codex|o[1-9]")),
    Unknown(0),
}

internal fun modelBrand(id: String, label: String = ""): ModelBrand {
    fun from(name: String) = ModelBrand.entries.firstOrNull { it.pattern?.containsMatchIn(name) == true }
    return from(id.substringAfterLast('/'))
        ?: label.takeUnless { it.equals(id, ignoreCase = true) }?.let(::from)
        ?: ModelBrand.Unknown
}

internal val ClaudeBrandOrange = Color(0xFFD97757)

internal fun modelLogoTint(brand: ModelBrand, fallback: Color): Color =
    if (brand == ModelBrand.Claude) ClaudeBrandOrange.copy(alpha = fallback.alpha) else fallback

internal fun agentLogoTint(agent: String, requested: Color?, fallback: Color): Color {
    if (agent == CLAUDE_AGENT) {
        val alpha = requested?.alpha ?: fallback.alpha
        return ClaudeBrandOrange.copy(alpha = alpha)
    }
    return requested ?: fallback
}

@Composable
internal fun ModelLogo(brand: ModelBrand) {
    if (brand == ModelBrand.Unknown) ChatGlyph(ChatIcon.ModelChoice)
    else Icon(
        painterResource(brand.mark),
        contentDescription = null,
        tint = modelLogoTint(brand, LocalContentColor.current),
        modifier = Modifier.size(22.dp),
    )
}

@Composable
internal fun AgentLogo(agent: String, size: Dp = 18.dp, tint: Color? = null) {
    when (agent) {
        CODEX_AGENT -> Icon(
            painterResource(R.drawable.ic_openai),
            contentDescription = null,
            tint = agentLogoTint(agent, tint, LocalContentColor.current),
            modifier = Modifier.size(size),
        )
        ANTIGRAVITY_AGENT -> Image(
            painterResource(R.drawable.ic_agent_antigravity),
            contentDescription = null,
            modifier = Modifier.size(size),
        )
        OPENCODE_AGENT -> Icon(
            painterResource(R.drawable.ic_agent_opencode),
            contentDescription = null,
            tint = agentLogoTint(agent, tint, LocalContentColor.current),
            modifier = Modifier.size(size),
        )
        CLAUDE_AGENT -> Icon(
            painterResource(R.drawable.ic_model_claude),
            contentDescription = null,
            tint = agentLogoTint(agent, tint, LocalContentColor.current),
            modifier = Modifier.size(size),
        )
        else -> ChatGlyph(
            ChatIcon.ModelChoice,
            color = tint ?: LocalContentColor.current,
            glyphSize = size,
        )
    }
}
