package dev.modex

import org.json.JSONObject
import org.junit.Assert.*
import org.junit.Test

class SessionStatusTest {
    @Test fun exhaustedUsageIsReportedUntilItsReset() {
        val limit = JSONObject("""{"limitId":"codex","primary":{"usedPercent":100,"windowDurationMins":300,"resetsAt":1700000030}}""")
        assertTrue(usageLimitWarning(limit, 1700000000).startsWith("Codex 5-hour usage limit reached. Resets"))
        assertEquals("", usageLimitWarning(limit, 1700000030))
        limit.getJSONObject("primary").put("usedPercent", 99.9)
        assertEquals("", usageLimitWarning(limit, 1700000000))
        limit.put("rateLimitReachedType", "workspace_member_usage_limit_reached")
        assertEquals("Codex workspace usage limit reached.", usageLimitWarning(limit, 1700000000))
    }
    @Test fun contextRemainingUsesCurrentTokensAndKeepsMissingDataUnavailable() {
        assertEquals(88, contextRemaining(SessionStatus(contextTokens = 1200, contextWindow = 10000)))
        assertEquals(0, contextRemaining(SessionStatus(contextTokens = 12000, contextWindow = 10000)))
        assertNull(contextRemaining(SessionStatus(contextTokens = -1, contextWindow = 10000)))
        assertNull(contextRemaining(SessionStatus(contextTokens = 0, contextWindow = null)))
    }

    @Test fun usageWindowsUseReportedDurationAndRemainingCapacity() {
        val weekly = RateLimitWindow(26.0, 10080, 1770000000)
        val fiveHours = RateLimitWindow(68.0, 300, 1770000100)
        val status = SessionStatus(primaryLimit = weekly, secondaryLimit = fiveHours)
        assertEquals(fiveHours, status.usageWindow(300))
        assertEquals(weekly, status.usageWindow(10080))
        assertEquals(32, fiveHours.remainingPercent())
        assertEquals(74, weekly.remainingPercent())
        assertNull(status.copy(primaryLimit = RateLimitWindow(0.0, 60, null)).usageWindow(10080))
        assertNull(fiveHours.copy(usedPercent = Double.NaN).remainingPercent())
        assertNull(fiveHours.copy(usedPercent = null).remainingPercent())
    }

    @Test fun parsesReportedSessionContextAndLimitsWithoutInventingZeros() {
        val result = JSONObject("""{
          "session":{"collaboration_mode":"plan","model":"gpt-6","effort":"high","approval_policy":"on-request","approvals_reviewer":"user","sandbox":"workspaceWrite","thread":{"id":"t1","cwd":"/work/modex","modelProvider":"openai"}},
          "token_usage":{"last":{"totalTokens":1200},"total":{"totalTokens":5400},"modelContextWindow":10000},
          "rate_limits":{"limitId":"codex","limitName":"Codex","planType":"pro","primary":{"usedPercent":25,"windowDurationMins":300,"resetsAt":1770000000}}
        }""")

        val status = readSessionStatus(result)

        assertEquals("plan", status.mode)
        assertEquals("/work/modex", status.workspace)
        assertEquals(1200L, status.contextTokens)
        assertEquals(5400L, status.totalTokens)
        assertEquals(10000L, status.contextWindow)
        assertEquals(25.0, status.primaryLimit?.usedPercent ?: -1.0, 0.01)
        assertNull(status.secondaryLimit)
    }

    @Test fun absentProviderMetricsStayUnavailable() {
        val status = readSessionStatus(JSONObject("""{"session":{"model":"fixture","thread":{"id":"t1","cwd":"/tmp"}},"token_usage":null,"rate_limits":null}"""))

        assertEquals("", status.mode)
        assertNull(status.contextTokens)
        assertNull(status.contextWindow)
        assertNull(status.totalTokens)
        assertNull(status.primaryLimit)
        assertNull(status.secondaryLimit)
    }

    @Test fun modeRequestUsesSelectedSessionWithoutStartingATurn() {
        val params = threadModeParams("thread-1", "/work/modex", "plan", "gpt-6", "high")

        assertEquals("thread-1", params.getString("thread_id"))
        assertEquals("/work/modex", params.getString("workspace"))
        assertEquals("plan", params.getString("mode"))
        assertEquals("gpt-6", params.getString("model"))
        assertEquals("high", params.getString("effort"))
        assertFalse(params.has("text"))
    }

    @Test fun contextSummaryUsesCurrentTurnAndClampsPercentage() {
        assertEquals("Context 12% · 1,200 / 10,000", contextSummary(SessionStatus(contextTokens = 1200, contextWindow = 10000)))
        assertEquals("Context 100% · 12,000 / 10,000", contextSummary(SessionStatus(contextTokens = 12000, contextWindow = 10000)))
        assertEquals("Context unavailable", contextSummary(SessionStatus(contextTokens = 0, contextWindow = null)))
    }

    @Test fun headerStatusSummaryIncludesQuotaAndParsesCredits() {
        val payload = JSONObject(
            """{
              "session":{"collaboration_mode":"plan","model":"gemini-4-neon-high","thread":{"id":"agy:1","cwd":"/work"}},
              "token_usage":{"last":{"totalTokens":260000},"modelContextWindow":1000000},
              "rate_limits":{
                "limitId":"antigravity",
                "primary":{"usedPercent":61.0,"windowDurationMins":300,"resetsAt":1900000000},
                "secondary":{"usedPercent":42.0,"windowDurationMins":10080,"resetsAt":1900500000},
                "credits":{"remaining":15.0}
              }
            }""",
        )
        val status = readSessionStatus(payload)
        assertEquals("plan", status.mode)
        assertEquals("gemini-4-neon-high", status.model)
        assertEquals(15.0, status.creditsRemaining ?: -1.0, 0.001)
        assertEquals("Context 26% · 5h 39% · 7d 58%", headerStatusSummary(status))
        assertEquals("Context 12% · 1,200 / 10,000", headerStatusSummary(SessionStatus(contextTokens = 1200, contextWindow = 10000)))
    }

    @Test fun modeControlSeparatesFreshUnknownFromUncertainFailure() {
        assertEquals(ModeControl("Enable Plan", "plan", refresh = false, accented = false, enabled = true), modeControl("", uncertain = false, changing = false))
        assertEquals(ModeControl("Mode unknown · Refresh", "", refresh = true, accented = false, enabled = true), modeControl("plan", uncertain = true, changing = false))
        assertEquals(ModeControl("Plan", "default", refresh = false, accented = true, enabled = true), modeControl("plan", uncertain = false, changing = false))
        assertEquals(ModeControl("Changing mode…", "", refresh = false, accented = false, enabled = false), modeControl("default", uncertain = false, changing = true))
    }

    @Test fun withRateLimitsUpdatesQuotasWhilePreservingSessionAndContext() {
        val base = SessionStatus(
            mode = "plan",
            model = "gpt-6",
            effort = "high",
            workspace = "/work/modex",
            contextTokens = 2400,
            contextWindow = 10000,
        )
        val codexLimits = JSONObject(
            """{
              "limitId":"codex",
              "planType":"pro",
              "primary":{"usedPercent":30.0,"windowDurationMins":300,"resetsAt":1900000000},
              "secondary":{"usedPercent":55.0,"windowDurationMins":10080,"resetsAt":1900500000}
            }""",
        )
        val updatedCodex = base.withRateLimits(codexLimits)
        assertEquals("plan", updatedCodex.mode)
        assertEquals("gpt-6", updatedCodex.model)
        assertEquals(2400L, updatedCodex.contextTokens)
        assertEquals(10000L, updatedCodex.contextWindow)
        assertEquals(70, updatedCodex.usageWindow(300)?.remainingPercent())
        assertEquals(45, updatedCodex.usageWindow(10080)?.remainingPercent())

        val agyLimits = JSONObject(
            """{
              "limitId":"antigravity",
              "limitName":"Gemini Models",
              "primary":{"usedPercent":20.0,"windowDurationMins":300},
              "secondary":{"usedPercent":10.0,"windowDurationMins":10080},
              "groups":[{"name":"Gemini Models","primary":{"usedPercent":20.0,"windowDurationMins":300},"secondary":{"usedPercent":10.0,"windowDurationMins":10080}}],
              "credits":{"remaining":18.0}
            }""",
        )
        val updatedAgy = updatedCodex.withRateLimits(agyLimits)
        assertEquals("antigravity", updatedAgy.limitId)
        assertEquals(1, updatedAgy.quotaGroups.size)
        assertEquals(18.0, updatedAgy.creditsRemaining ?: -1.0, 0.001)
        assertEquals(2400L, updatedAgy.contextTokens)
    }

    @Test fun codexRateLimitMergePreventsOutOfOrderSubagentRegression() {
        val now = 1796140000L
        val current = SessionStatus(
            limitId = "codex",
            planType = "pro",
            contextTokens = 4000L,
            contextWindow = 100000L,
            primaryLimit = RateLimitWindow(36.0, 300, 1796148294L),
            secondaryLimit = RateLimitWindow(20.0, 10080, 1796700000L),
        )
        val outOfOrderEvent = JSONObject(
            """{
              "limitId":"codex",
              "planType":"pro",
              "primary":{"usedPercent":35.0,"windowDurationMins":300,"resetsAt":1796148295},
              "secondary":{"usedPercent":19.0,"windowDurationMins":10080,"resetsAt":1796699999}
            }""",
        )

        val mergedEvent = current.mergeRateLimits(outOfOrderEvent, nowSeconds = now)
        assertEquals(64, mergedEvent.usageWindow(300)?.remainingPercent())
        assertEquals(80, mergedEvent.usageWindow(10080)?.remainingPercent())
        assertEquals(1796148295L, mergedEvent.usageWindow(300)?.resetsAt)
        assertEquals(1796700000L, mergedEvent.usageWindow(10080)?.resetsAt)

        // Silent threads/status poll with stale lower usage keeps monotonic rate limits while updating context.
        val stalePoll = current.copy(
            contextTokens = 5200L,
            primaryLimit = RateLimitWindow(35.0, 300, 1796148293L),
            secondaryLimit = RateLimitWindow(19.0, 10080, 1796700001L),
        )
        val mergedPoll = mergeSessionRateLimits(current, stalePoll, nowSeconds = now)
        assertEquals(5200L, mergedPoll.contextTokens)
        assertEquals(64, mergedPoll.usageWindow(300)?.remainingPercent())
        assertEquals(80, mergedPoll.usageWindow(10080)?.remainingPercent())
    }

    @Test fun codexRateLimitMergeAcceptsMonotonicIncrease() {
        val now = 1796140000L
        val current = SessionStatus(
            limitId = "codex",
            planType = "pro",
            primaryLimit = RateLimitWindow(36.0, 300, 1796148294L),
            secondaryLimit = RateLimitWindow(20.0, 10080, 1796700000L),
        )
        val higherUsage = JSONObject(
            """{
              "limitId":"codex",
              "planType":"pro",
              "primary":{"usedPercent":37.0,"windowDurationMins":300,"resetsAt":1796148295},
              "secondary":{"usedPercent":21.0,"windowDurationMins":10080,"resetsAt":1796700001}
            }""",
        )

        val merged = current.mergeRateLimits(higherUsage, nowSeconds = now)
        assertEquals(63, merged.usageWindow(300)?.remainingPercent())
        assertEquals(79, merged.usageWindow(10080)?.remainingPercent())
    }

    @Test fun codexRateLimitMergeAcceptsGenuineWindowReset() {
        val prevReset = 1796148294L
        val current = SessionStatus(
            limitId = "codex",
            planType = "pro",
            primaryLimit = RateLimitWindow(36.0, 300, prevReset),
            secondaryLimit = RateLimitWindow(20.0, 10080, 1796700000L),
        )

        // New fixed window (resetsAt jumps +5h): accepts fresh 0% usage.
        val rolledWindow = JSONObject(
            """{
              "limitId":"codex",
              "planType":"pro",
              "primary":{"usedPercent":0.0,"windowDurationMins":300,"resetsAt":${prevReset + 18000L}},
              "secondary":{"usedPercent":20.0,"windowDurationMins":10080,"resetsAt":1796700000}
            }""",
        )
        val afterRoll = current.mergeRateLimits(rolledWindow, nowSeconds = prevReset - 100L)
        assertEquals(100, afterRoll.usageWindow(300)?.remainingPercent())

        // Expired previous window (nowSeconds >= previous.resetsAt): accepts fresh 0% usage even if resetsAt is close.
        val afterExpiry = current.mergeRateLimits(
            JSONObject("""{"limitId":"codex","planType":"pro","primary":{"usedPercent":0.0,"windowDurationMins":300,"resetsAt":${prevReset + 10L}}}"""),
            nowSeconds = prevReset,
        )
        assertEquals(100, afterExpiry.usageWindow(300)?.remainingPercent())
    }

    @Test fun rateLimitMergeAcceptsProviderChangeAntigravityUpdatesAndNullWindows() {
        val now = 1796140000L
        val codex = SessionStatus(
            limitId = "codex",
            planType = "pro",
            primaryLimit = RateLimitWindow(80.0, 300, 1796148294L),
        )
        val antigravity = JSONObject(
            """{
              "limitId":"antigravity",
              "primary":{"usedPercent":10.0,"windowDurationMins":300,"resetsAt":1796148294}
            }""",
        )

        val switched = codex.mergeRateLimits(antigravity, nowSeconds = now)
        assertEquals("antigravity", switched.limitId)
        assertEquals(90, switched.usageWindow(300)?.remainingPercent())

        // Antigravity updates accept fresh lower usage directly without Codex monotonic clamping.
        val agyUpdated = switched.copy(primaryLimit = RateLimitWindow(50.0, 300, 1796148294L))
            .mergeRateLimits(antigravity, nowSeconds = now)
        assertEquals(90, agyUpdated.usageWindow(300)?.remainingPercent())

        // Different plan type on Codex also accepts fresh snapshot directly.
        val planChanged = codex.mergeRateLimits(
            JSONObject("""{"limitId":"codex","planType":"team","primary":{"usedPercent":5.0,"windowDurationMins":300,"resetsAt":1796148294}}"""),
            nowSeconds = now,
        )
        assertEquals(95, planChanged.usageWindow(300)?.remainingPercent())

        assertNull(mergeRateLimitWindow(codex.primaryLimit, null, now))
        assertEquals(codex.primaryLimit, mergeRateLimitWindow(null, codex.primaryLimit, now))
    }

    @Test fun mergeRateLimitSnapshotKeepsUsageLimitWarningAcrossStaleRegression() {
        val now = 1796140000L
        val exhausted = JSONObject(
            """{"limitId":"codex","planType":"pro","primary":{"usedPercent":100.0,"windowDurationMins":300,"resetsAt":1796148294}}""",
        )
        val staleLower = JSONObject(
            """{"limitId":"codex","planType":"pro","primary":{"usedPercent":99.0,"windowDurationMins":300,"resetsAt":1796148293}}""",
        )
        val merged = mergeRateLimitSnapshot(exhausted, staleLower, nowSeconds = now)
        assertTrue(usageLimitWarning(merged, nowSeconds = now).contains("5-hour usage limit reached"))
        assertEquals(100.0, merged.getJSONObject("primary").getDouble("usedPercent"), 0.001)
    }

    @Test fun openCodeStatusParsesPrimaryAgentsContextAndGoLimits() {
        val statusPayload = JSONObject(
            """{
              "session":{
                "collaboration_mode":"builder",
                "model":"opencode-go/deepseek-v4-pro",
                "effort":"high",
                "available_modes":[
                  {"id":"builder","label":"builder","description":"Lead builder","model":"opencode-go/deepseek-v4-pro"},
                  {"id":"build","label":"Build","description":"Default build"},
                  {"id":"plan","label":"Plan","description":"Read-only planner"},
                  {"id":"quick-answer","label":"quick-answer","model":"opencode-go/deepseek-v4.1-flash"}
                ],
                "thread":{"id":"oc:1","cwd":"/work/modex","modelProvider":"opencode-go"}
              },
              "token_usage":{"last":{"totalTokens":16000},"total":{"totalTokens":32000},"modelContextWindow":128000},
              "rate_limits":{
                "limitId":"opencode",
                "limitName":"OpenCode Go",
                "planType":"OpenCode Go",
                "primary":{"usedPercent":25.0,"windowDurationMins":300,"resetsAt":1900000000},
                "secondary":{"usedPercent":40.0,"windowDurationMins":10080,"resetsAt":1900500000}
              }
            }""",
        )
        val status = readSessionStatus(statusPayload)
        assertEquals("builder", status.mode)
        assertEquals(4, status.availableModes.size)
        assertEquals("Lead builder · opencode-go/deepseek-v4-pro", status.availableModes[0].subtitleText())
        assertEquals("opencode-go/deepseek-v4.1-flash", status.availableModes[3].subtitleText())
        assertEquals("builder", primaryAgentLabel(status))
        assertEquals("Plan", primaryAgentLabel(status, "plan"))
        assertEquals("Context 12% · 5h 75% · 7d 60%", headerStatusSummary(status))

        // Partial mode switch response preserves metrics & availableModes when omitted
        val switched = readSessionStatus(
            JSONObject("""{"collaboration_mode":"plan","model":"opencode-go/deepseek-v4-pro","thread":{"id":"oc:1","cwd":"/work/modex"}}"""),
            previous = status,
        )
        assertEquals("plan", switched.mode)
        assertEquals(4, switched.availableModes.size)
        assertEquals(16000L, switched.contextTokens)
        assertEquals(128000L, switched.contextWindow)

        // OpenCode usage limit warning names OpenCode
        val exhausted = JSONObject("""{"limitId":"opencode","primary":{"usedPercent":100.0,"windowDurationMins":300,"resetsAt":1900000000}}""")
        assertTrue(usageLimitWarning(exhausted, nowSeconds = 1800000000L).startsWith("OpenCode 5-hour usage limit reached."))

        // OpenCode threadModeParams allows custom primary agents and optional model/effort
        val ocParams = threadModeParams("oc:1", "/work/modex", "quick-answer", "", "", agent = OPENCODE_AGENT)
        assertEquals("quick-answer", ocParams.getString("mode"))
        assertFalse(ocParams.has("model"))
        assertThrows(IllegalArgumentException::class.java) {
            threadModeParams("t1", "/work/modex", "quick-answer", "gpt-6", "", agent = CODEX_AGENT)
        }

        // Live tokenUsage update: total-only does NOT bump contextRevision so in-flight threads/status populates contextWindow
        val totalOnly = applyTokenUsageUpdate(
            SessionStatus(workspace = "/work/modex"),
            JSONObject("""{"tokenUsage":{"total":{"totalTokens":15000}}}"""),
        )
        assertNotNull(totalOnly)
        assertEquals(15000L, totalOnly!!.first.totalTokens)
        assertNull(totalOnly.first.contextTokens)
        assertFalse(totalOnly.second)

        // Full last + window update bumps contextRevision
        val fullUpdate = applyTokenUsageUpdate(
            totalOnly.first,
            JSONObject("""{"tokenUsage":{"last":{"totalTokens":8000},"total":{"totalTokens":23000},"modelContextWindow":128000}}"""),
        )
        assertNotNull(fullUpdate)
        assertEquals(8000L, fullUpdate!!.first.contextTokens)
        assertEquals(128000L, fullUpdate.first.contextWindow)
        assertEquals(23000L, fullUpdate.first.totalTokens)
        assertTrue(fullUpdate.second)

        // Compaction reset (tokenUsage: null) clears context and bumps contextRevision
        val reset = applyTokenUsageUpdate(fullUpdate.first, JSONObject("""{"tokenUsage":null}"""))
        assertNotNull(reset)
        assertNull(reset!!.first.contextTokens)
        assertNull(reset.first.contextWindow)
        assertEquals(23000L, reset.first.totalTokens)
        assertTrue(reset.second)
    }

    @Test fun sessionStatusPollScheduleWakesOnQuotaResetAndBacksOffCleanly() {
        val nowSec = 1_800_000_000L
        val nowMs = nowSec * 1000L

        // Idle with no status: gentle 60s foreground heartbeat.
        assertEquals(
            IDLE_SESSION_STATUS_POLL_MS,
            nextSessionStatusPollDelayMs(busy = false, showSessionSheet = false, antigravity = true, status = null, nowMs = nowMs),
        )
        // Busy Codex/OpenCode polls every 5s; busy Antigravity polls every 15s; open sheet 10s (Antigravity) / 5s (Codex).
        assertEquals(
            BUSY_SESSION_STATUS_POLL_MS,
            nextSessionStatusPollDelayMs(busy = true, showSessionSheet = false, antigravity = false, status = null, nowMs = nowMs),
        )
        assertEquals(
            BUSY_ANTIGRAVITY_STATUS_POLL_MS,
            nextSessionStatusPollDelayMs(busy = true, showSessionSheet = false, antigravity = true, status = null, nowMs = nowMs),
        )
        assertEquals(
            SHEET_SESSION_STATUS_POLL_MS,
            nextSessionStatusPollDelayMs(busy = false, showSessionSheet = true, antigravity = true, status = null, nowMs = nowMs),
        )

        // Idle chat with 5h window resetting in 18s wakes at 20s (2s after reset) instead of waiting 60s.
        val upcomingStatus = SessionStatus(
            primaryLimit = RateLimitWindow(usedPercent = 16.0, windowDurationMins = 300, resetsAt = nowSec + 18L),
            secondaryLimit = RateLimitWindow(usedPercent = 7.0, windowDurationMins = 10080, resetsAt = nowSec + 86_400L),
        )
        assertEquals(
            20_000L,
            nextSessionStatusPollDelayMs(busy = false, showSessionSheet = false, antigravity = true, status = upcomingStatus, nowMs = nowMs),
        )

        // Already-expired window (resetsAt <= now) refreshes in 1s on first try, then backs off 30s to avoid spin-looping.
        val expiredStatus = SessionStatus(
            primaryLimit = RateLimitWindow(usedPercent = 16.0, windowDurationMins = 300, resetsAt = nowSec - 5L),
        )
        assertEquals(
            1_000L,
            nextSessionStatusPollDelayMs(busy = false, showSessionSheet = false, antigravity = true, status = expiredStatus, nowMs = nowMs, lastExpiredPollMs = 0L),
        )
        assertEquals(
            25_000L,
            nextSessionStatusPollDelayMs(busy = false, showSessionSheet = false, antigravity = true, status = expiredStatus, nowMs = nowMs, lastExpiredPollMs = nowMs - 5_000L),
        )
        assertEquals(
            1_000L,
            nextSessionStatusPollDelayMs(busy = false, showSessionSheet = false, antigravity = true, status = expiredStatus, nowMs = nowMs, lastExpiredPollMs = nowMs - 30_000L),
        )

        // Window already at 100% remaining (usedPercent == 0.0) ignores past/upcoming resetsAt and stays on 60s idle heartbeat.
        val fullStatus = SessionStatus(
            primaryLimit = RateLimitWindow(usedPercent = 0.0, windowDurationMins = 300, resetsAt = nowSec - 10L),
        )
        assertNull(soonestActiveQuotaResetMs(fullStatus))
        assertEquals(
            IDLE_SESSION_STATUS_POLL_MS,
            nextSessionStatusPollDelayMs(busy = false, showSessionSheet = false, antigravity = true, status = fullStatus, nowMs = nowMs),
        )

        // Near-Long.MAX_VALUE resetsAt with epoch-0 nowMs must not overflow to a negative delay.
        val farFutureStatus = SessionStatus(
            primaryLimit = RateLimitWindow(usedPercent = 25.0, windowDurationMins = 300, resetsAt = Long.MAX_VALUE / 1000L),
        )
        assertEquals(
            IDLE_SESSION_STATUS_POLL_MS,
            nextSessionStatusPollDelayMs(busy = false, showSessionSheet = false, antigravity = true, status = farFutureStatus, nowMs = 0L),
        )
    }

    @Test fun usageLimitWarningFormatsClaudeCodeProviderLabel() {
        val now = 1796140000L
        val exhausted = JSONObject(
            """{"limitId":"claude","planType":"max","primary":{"usedPercent":100.0,"windowDurationMins":300,"resetsAt":1796148294}}""",
        )
        val warning = usageLimitWarning(exhausted, nowSeconds = now)
        assertTrue(warning.startsWith("Claude Code 5-hour usage limit reached"))
    }
}
