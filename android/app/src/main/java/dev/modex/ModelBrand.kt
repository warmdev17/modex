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
internal val ClaudeBrandOrangeLight = Color(0xFFB54925)
internal val DeepSeekBrandBlue = Color(0xFF4D6BFE)
internal val QwenBrandViolet = Color(0xFF6B63FF)
internal val GlmBrandBlue = Color(0xFF4E73FF)
internal val OpenAiBrandWhite = Color(0xFFECEFF4)
internal val OpenCodeBrandWhite = Color(0xFFE2E8F0)
internal val OpenAiBrandInk = Color(0xFF1F2328)
internal val OpenCodeBrandInk = Color(0xFF1E293B)

internal fun isMulticolorModelBrand(brand: ModelBrand): Boolean = when (brand) {
    ModelBrand.Gemini, ModelBrand.Mistral, ModelBrand.Kimi, ModelBrand.Llama -> true
    else -> false
}

internal fun modelLogoTint(brand: ModelBrand, fallback: Color, isDark: Boolean = true): Color {
    val alpha = fallback.alpha
    return when (brand) {
        ModelBrand.Claude -> (if (isDark) ClaudeBrandOrange else ClaudeBrandOrangeLight).copy(alpha = alpha)
        ModelBrand.DeepSeek -> DeepSeekBrandBlue.copy(alpha = alpha)
        ModelBrand.Qwen -> QwenBrandViolet.copy(alpha = alpha)
        ModelBrand.GLM -> GlmBrandBlue.copy(alpha = alpha)
        ModelBrand.OpenAI -> (if (isDark) OpenAiBrandWhite else OpenAiBrandInk).copy(alpha = alpha)
        ModelBrand.Gemini, ModelBrand.Mistral, ModelBrand.Kimi, ModelBrand.Llama -> Color.Unspecified
        ModelBrand.Unknown -> fallback
    }
}

internal fun agentLogoTint(agent: String, requested: Color?, fallback: Color, isDark: Boolean = true): Color {
    val alpha = requested?.alpha ?: fallback.alpha
    return when (agent) {
        CLAUDE_AGENT -> (if (isDark) ClaudeBrandOrange else ClaudeBrandOrangeLight).copy(alpha = alpha)
        CODEX_AGENT -> (if (isDark) OpenAiBrandWhite else OpenAiBrandInk).copy(alpha = alpha)
        OPENCODE_AGENT -> (if (isDark) OpenCodeBrandWhite else OpenCodeBrandInk).copy(alpha = alpha)
        ANTIGRAVITY_AGENT -> Color.Unspecified
        else -> requested ?: fallback
    }
}

@Composable
internal fun ModelLogo(brand: ModelBrand, size: Dp = 22.dp) {
    val alpha = LocalContentColor.current.alpha
    val isDark = LocalModexPalette.current.isDark
    when {
        brand == ModelBrand.Unknown -> ChatGlyph(ChatIcon.ModelChoice, glyphSize = size)
        isMulticolorModelBrand(brand) -> Image(
            painterResource(brand.mark),
            contentDescription = null,
            alpha = alpha,
            modifier = Modifier.size(size),
        )
        else -> Icon(
            painterResource(brand.mark),
            contentDescription = null,
            tint = modelLogoTint(brand, LocalContentColor.current, isDark = isDark),
            modifier = Modifier.size(size),
        )
    }
}

@Composable
internal fun AgentLogo(agent: String, size: Dp = 18.dp, tint: Color? = null) {
    val fallback = LocalContentColor.current
    val alpha = tint?.alpha ?: fallback.alpha
    val isDark = LocalModexPalette.current.isDark
    when (agent) {
        CODEX_AGENT -> Icon(
            painterResource(R.drawable.ic_openai),
            contentDescription = null,
            tint = agentLogoTint(agent, tint, fallback, isDark = isDark),
            modifier = Modifier.size(size),
        )
        ANTIGRAVITY_AGENT -> Image(
            painterResource(R.drawable.ic_agent_antigravity),
            contentDescription = null,
            alpha = alpha,
            modifier = Modifier.size(size),
        )
        OPENCODE_AGENT -> Icon(
            painterResource(R.drawable.ic_agent_opencode),
            contentDescription = null,
            tint = agentLogoTint(agent, tint, fallback, isDark = isDark),
            modifier = Modifier.size(size),
        )
        CLAUDE_AGENT -> Icon(
            painterResource(R.drawable.ic_model_claude),
            contentDescription = null,
            tint = agentLogoTint(agent, tint, fallback, isDark = isDark),
            modifier = Modifier.size(size),
        )
        else -> ChatGlyph(
            ChatIcon.ModelChoice,
            color = tint ?: fallback,
            glyphSize = size,
        )
    }
}

@Composable
internal fun BrowserBrandLogo(brand: String, size: Dp = 16.dp) {
    val palette = LocalModexPalette.current
    val norm = brand.trim().lowercase()
    when (norm) {
        "chrome", "google-chrome" -> Image(
            painterResource(R.drawable.ic_browser_chrome),
            contentDescription = null,
            modifier = Modifier.size(size),
        )
        "brave" -> Image(
            painterResource(R.drawable.ic_browser_brave),
            contentDescription = null,
            modifier = Modifier.size(size),
        )
        "edge", "msedge" -> Image(
            painterResource(R.drawable.ic_browser_edge),
            contentDescription = null,
            modifier = Modifier.size(size),
        )
        "chromium" -> Image(
            painterResource(R.drawable.ic_browser_chromium),
            contentDescription = null,
            modifier = Modifier.size(size),
        )
        else -> ChatGlyph(
            ChatIcon.Computer,
            color = palette.accent,
            glyphSize = size,
        )
    }
}
