package dev.modex

import androidx.compose.ui.graphics.Color
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class ModelBrandTest {
    @Test fun modelFamilyWinsOverProviderAndDisplayLabel() {
        assertEquals(ModelBrand.DeepSeek, modelBrand("opencode-go/deepseek-v4", "DeepSeek V4"))
        assertEquals(ModelBrand.Gemini, modelBrand("openai/GEMINI_3_PRO", "Claude Opus"))
        assertEquals(ModelBrand.Claude, modelBrand("gemini/opaque", "Claude Opus 4.6"))
        assertEquals(ModelBrand.Claude, modelBrand("opaque", "Claude Opus 4.6 / Thinking"))
        assertEquals(ModelBrand.Claude, modelBrand("fable", "Fable · claude-fable-5-2"))
        assertEquals(ModelBrand.OpenAI, modelBrand("gpt-6.2-sol"))
    }

    @Test fun unmatchedNamesUseNeutralIcon() {
        assertEquals(ModelBrand.Unknown, modelBrand("openai/custom", "Superclaude and qwenish"))
        assertEquals(ModelBrand.Unknown, modelBrand("openai/custom", "openai/custom"))
        assertEquals(ModelBrand.Unknown, modelBrand("opus5ish"))
        assertEquals(ModelBrand.Unknown, modelBrand(""))
    }

    @Test fun recognizesAdditionalFamilies() {
        assertEquals(ModelBrand.Qwen, modelBrand("qwen3.5-plus"))
        assertEquals(ModelBrand.Kimi, modelBrand("moonshotai/Kimi-K2"))
        assertEquals(ModelBrand.GLM, modelBrand("z-ai/glm-5"))
        assertEquals(ModelBrand.Llama, modelBrand("meta-llama/llama3.3"))
        assertEquals(ModelBrand.Mistral, modelBrand("devstral-small"))
    }

    @Test fun modelLogosUseAuthenticBrandColorsOrMulticolorVectors() {
        assertTrue(isMulticolorModelBrand(ModelBrand.Gemini))
        assertTrue(isMulticolorModelBrand(ModelBrand.Mistral))
        assertTrue(isMulticolorModelBrand(ModelBrand.Kimi))
        assertTrue(isMulticolorModelBrand(ModelBrand.Llama))
        assertFalse(isMulticolorModelBrand(ModelBrand.Claude))
        assertFalse(isMulticolorModelBrand(ModelBrand.DeepSeek))

        assertEquals(Color.Unspecified, modelLogoTint(ModelBrand.Gemini, Mocha.Blue))
        assertEquals(Color.Unspecified, modelLogoTint(ModelBrand.Mistral, Mocha.Blue))
        assertEquals(ClaudeBrandOrange, modelLogoTint(ModelBrand.Claude, Color.White))
        assertEquals(ClaudeBrandOrange.copy(alpha = 0.38f), modelLogoTint(ModelBrand.Claude, Color.White.copy(alpha = 0.38f)))
        assertEquals(DeepSeekBrandBlue, modelLogoTint(ModelBrand.DeepSeek, Color.White))
        assertEquals(QwenBrandViolet, modelLogoTint(ModelBrand.Qwen, Color.White))
        assertEquals(GlmBrandBlue, modelLogoTint(ModelBrand.GLM, Color.White))
        assertEquals(OpenAiBrandWhite, modelLogoTint(ModelBrand.OpenAI, Mocha.Blue))
    }

    @Test fun agentLogosNeverShiftToSelectionAccentColor() {
        assertEquals(ClaudeBrandOrange, agentLogoTint(CLAUDE_AGENT, Mocha.Blue, Mocha.Text))
        assertEquals(ClaudeBrandOrange.copy(alpha = 0.55f), agentLogoTint(CLAUDE_AGENT, Mocha.Subtext.copy(alpha = 0.55f), Mocha.Text))
        assertEquals(OpenAiBrandWhite, agentLogoTint(CODEX_AGENT, Mocha.Blue, Mocha.Text))
        assertNotEquals(Mocha.Blue, agentLogoTint(CODEX_AGENT, Mocha.Blue, Mocha.Text))
        assertEquals(OpenAiBrandWhite.copy(alpha = 0.55f), agentLogoTint(CODEX_AGENT, Mocha.Subtext.copy(alpha = 0.55f), Mocha.Text))
        assertEquals(OpenCodeBrandWhite, agentLogoTint(OPENCODE_AGENT, Mocha.Blue, Mocha.Text))
        assertNotEquals(Mocha.Blue, agentLogoTint(OPENCODE_AGENT, Mocha.Blue, Mocha.Text))
        assertEquals(OpenCodeBrandWhite.copy(alpha = 0.55f), agentLogoTint(OPENCODE_AGENT, Mocha.Subtext.copy(alpha = 0.55f), Mocha.Text))
        assertEquals(Color.Unspecified, agentLogoTint(ANTIGRAVITY_AGENT, Mocha.Blue, Mocha.Text))
    }
}
