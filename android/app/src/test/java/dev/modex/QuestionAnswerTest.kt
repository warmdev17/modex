package dev.modex

import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assert.*
import org.junit.Test

class QuestionAnswerTest {
    private val questions = JSONArray("""[
        {"id":"approach","question":"How?","options":[{"label":"Safe"},{"label":"Fast"}]},
        {"id":"detail","question":"Any details?"}
    ]""")

    @Test fun requiresEveryQuestionAndRejectsBlankCustomText() {
        assertNull(questionAnswerResult(questions, emptyMap(), emptyMap()))
        assertNull(questionAnswerResult(questions, mapOf("approach" to 0), mapOf("detail" to "  \n")))
        assertNull(questionAnswerResult(questions, mapOf("approach" to -1), mapOf("detail" to "details")))
        assertNull(questionAnswerResult(questions, mapOf("approach" to 99), mapOf("detail" to "details")))
        assertNull(questionAnswerResult(JSONArray(), emptyMap(), emptyMap()))
    }

    @Test fun selectedOptionWinsOverRetainedCustomDraftAndOnlyRequestedIdsAreSent() {
        val result = questionAnswerResult(questions, mapOf("approach" to 1),
            mapOf("approach" to "old custom draft", "detail" to "keep history", "stale" to "do not send"))!!
        val answers = result.getJSONObject("answers")
        assertEquals(2, answers.length())
        assertEquals("Fast", answers.getJSONObject("approach").getJSONArray("answers").getString(0))
        assertEquals("keep history", answers.getJSONObject("detail").getJSONArray("answers").getString(0))
    }

    @Test fun otherAndPlainTextUseTheirOwnDraftsWithoutMutatingThem() {
        val drafts = mapOf("approach" to " My own approach ", "detail" to "Line 1\nLine 2")
        val result = questionAnswerResult(questions, mapOf("approach" to -1), drafts)!!.getJSONObject("answers")
        assertEquals(drafts["approach"], result.getJSONObject("approach").getJSONArray("answers").getString(0))
        assertEquals(drafts["detail"], result.getJSONObject("detail").getJSONArray("answers").getString(0))
    }

    @Test fun nativeOptionValuesAreSentUnderTheirQuestionIdsAcrossMultipleQuestions() {
        val nativeQuestions = JSONArray("""[
            {"id":"color","question":"Color?","allowOther":false,"options":[
                {"label":"Amber","value":"1"},{"label":"Blue","value":"2"}
            ]},
            {"id":"detail","question":"Why?"}
        ]""")

        val answers = questionAnswerResult(
            nativeQuestions,
            mapOf("color" to 0),
            mapOf("detail" to "Works with the theme")
        )!!.getJSONObject("answers")

        assertEquals("1", answers.getJSONObject("color").getJSONArray("answers").getString(0))
        assertEquals("Works with the theme", answers.getJSONObject("detail").getJSONArray("answers").getString(0))
    }

    @Test fun nativeOtherUsesItsOwnKeyEvenWhenTextEqualsAnOptionLabel() {
        val nativeQuestions = JSONArray("""[{
            "id":"color","question":"Color?","otherId":"color_other",
            "options":[{"label":"Amber","value":"1"}]
        }]""")

        val answers = questionAnswerResult(
            nativeQuestions,
            mapOf("color" to -1),
            mapOf("color" to "Amber")
        )!!.getJSONObject("answers")

        assertEquals(1, answers.length())
        assertFalse(answers.has("color"))
        assertEquals("Amber", answers.getJSONObject("color_other").getJSONArray("answers").getString(0))
    }

    @Test fun unavailableOtherInvalidSelectionsAndMissingKeysAreRejected() {
        val fixed = JSONArray("""[{
            "id":"color","question":"Color?","allowOther":false,
            "options":[{"label":"Amber","value":"1"}]
        }]""")
        assertNull(questionAnswerResult(fixed, mapOf("color" to -1), mapOf("color" to "custom")))
        assertNull(questionAnswerResult(fixed, mapOf("color" to 1), emptyMap()))
        assertNull(questionAnswerResult(fixed, emptyMap(), emptyMap()))
        assertNull(questionAnswerResult(JSONArray("""[{"question":"Missing id"}]"""), emptyMap(), emptyMap()))
    }

    @Test fun malformedNativeValuesDoNotFallBackToTheVisibleLabel() {
        for (value in listOf("123", "null", "\" \"", "{}")) {
            val nativeQuestions = JSONArray("""[{
                "id":"color","question":"Color?",
                "options":[{"label":"Amber","value":$value}]
            }]""")
            assertNull(questionAnswerResult(nativeQuestions, mapOf("color" to 0), emptyMap()))
        }
    }

    @Test fun duplicateQuestionAndOtherKeysCannotSilentlyReplaceAnswers() {
        val duplicateQuestion = JSONArray("""[{"id":"same","question":"First?"},{"id":"same","question":"Second?"}]""")
        assertNull(questionAnswerResult(duplicateQuestion, emptyMap(), mapOf("same" to "text")))

        val duplicateOther = JSONArray("""[
            {"id":"color","otherId":"detail","options":[{"label":"Amber","value":"1"}]},
            {"id":"detail","question":"Details?"}
        ]""")
        assertNull(questionAnswerResult(duplicateOther, mapOf("color" to -1),
            mapOf("color" to "different shade", "detail" to "detail")))
        assertNull(questionAnswerResult(duplicateOther, mapOf("color" to 0), mapOf("detail" to "detail")))
    }

    @Test fun malformedQuestionsReturnNoAnswer() {
        assertNull(questionAnswerResult(JSONArray("""[false]"""), emptyMap(), emptyMap()))
        assertNull(questionAnswerResult(JSONArray("""[{"id":42}]"""), emptyMap(), mapOf("42" to "text")))
        assertNull(questionAnswerResult(JSONArray("""[{"id":"q","options":42}]"""), emptyMap(), mapOf("q" to "text")))
        assertNull(questionAnswerResult(JSONArray("""[{"id":"q"}]"""), emptyMap(), mapOf("q" to "text")))
    }

    @Test fun malformedSiblingOptionInvalidatesTheFormEvenWithAValidSelection() {
        for (sibling in listOf("null", """{"value":"2"}""", """{"label":"Blue","value":false}""")) {
            val form = JSONArray("""[{"id":"color","question":"Color?","options":[{"label":"Amber","value":"1"},$sibling]}]""")
            assertNull(questionAnswerResult(form, mapOf("color" to 0), emptyMap()))
        }
    }

    @Test fun otherKeyRequiresOptionsAndAvailableOther() {
        val text = JSONArray("""[{"id":"color","question":"Color?","otherId":"color_other"}]""")
        assertNull(questionAnswerResult(text, emptyMap(), mapOf("color" to "Amber")))
        val fixed = JSONArray("""[{"id":"color","question":"Color?","otherId":"color_other","allowOther":false,
            "options":[{"label":"Amber","value":"1"}]}]""")
        assertNull(questionAnswerResult(fixed, mapOf("color" to 0), emptyMap()))
    }

    @Test fun nativeWriteInCannotExceed4096Utf8Bytes() {
        val form = JSONArray("""[{"id":"color","question":"Color?","otherId":"color_other",
            "options":[{"label":"Amber","value":"1"}]}]""")
        val boundary = "🙂".repeat(1024)
        val selection = mapOf("color" to -1)
        val answers = questionAnswerResult(form, selection, mapOf("color" to boundary))!!.getJSONObject("answers")
        assertEquals(boundary, answers.getJSONObject("color_other").getJSONArray("answers").getString(0))
        assertNull(questionAnswerResult(form, selection, mapOf("color" to boundary + "🙂")))
    }

    @Test fun nativeTextRejectsNulButLegacyDraftsKeepTheirOriginalContents() {
        val form = JSONArray("""[
            {"id":"color","question":"Color?","options":[{"label":"Amber","value":"1"}]},
            {"id":"detail","question":"Details?"}
        ]""")
        val withNul = "line\u0000end"
        assertNull(questionAnswerResult(form, mapOf("color" to 0), mapOf("detail" to withNul)))

        val legacy = JSONArray("""[{"id":"detail","question":"Details?"}]""")
        for (draft in listOf(withNul, "🙂".repeat(1025))) {
            val answers = questionAnswerResult(legacy, emptyMap(), mapOf("detail" to draft))!!.getJSONObject("answers")
            assertEquals(draft, answers.getJSONObject("detail").getJSONArray("answers").getString(0))
        }
    }

    @Test fun explicitCancelIdentifiesNativeTextWithoutOptionMetadata() {
        val form = parseQuestionForm(JSONObject("""{
            "questions":[{"id":"detail","question":"Details?"}],"availableDecisions":["cancel"]
        }"""))!!
        assertNull(form.answerResult(emptyMap(), mapOf("detail" to "line\u0000end")))
        assertNull(form.answerResult(emptyMap(), mapOf("detail" to "🙂".repeat(1025))))
        val result = form.answerResult(emptyMap(), mapOf("detail" to "revised"))
        assertEquals("revised", result!!.getJSONObject("answers").getJSONObject("detail").getJSONArray("answers").getString(0))
    }

    @Test fun nullOptionsStillAllowLegacyTextAnswers() {
        val textQuestion = JSONArray("""[{"id":"detail","question":"Details?","options":null}]""")
        val answers = questionAnswerResult(textQuestion, emptyMap(), mapOf("detail" to "text"))!!
            .getJSONObject("answers")
        assertEquals("text", answers.getJSONObject("detail").getJSONArray("answers").getString(0))
    }

    @Test fun cancelResultRequiresAnExplicitCancelOffer() {
        assertNull(questionCancelResult(JSONObject()))
        assertNull(questionCancelResult(JSONObject("""{"availableDecisions":[]}""")))
        assertNull(questionCancelResult(JSONObject("""{"availableDecisions":["decline"]}""")))
        assertNull(questionCancelResult(JSONObject("""{"availableDecisions":"cancel"}""")))
        val result = questionCancelResult(JSONObject("""{"availableDecisions":["cancel"]}"""))!!
        assertEquals(1, result.length())
        assertEquals("cancel", result.getString("decision"))
    }

    private fun questionAnswerResult(questions: JSONArray, selections: Map<String, Int>, drafts: Map<String, String>): JSONObject? =
        parseQuestionForm(JSONObject().put("questions", questions))?.answerResult(selections, drafts)
}
