package dev.modex

import org.json.JSONObject
import org.junit.Assert.*
import org.junit.Test

class AgentOrchestratorModelTest {
    @Test fun backendCapabilitiesParsesAccountAndOrchestratorFlags() {
        val full = BackendCapabilities.fromReady(
            JSONObject(
                """{
                    "ready":true,
                    "instance":"codex",
                    "backend":"codex",
                    "capabilities":["agent_discovery","agent_accounts","orchestrator_config"]
                }""",
            ),
        )
        assertTrue(full.agentAccounts)
        assertTrue(full.orchestratorConfig)
        for (method in listOf(
            "accounts/list",
            "accounts/create",
            "accounts/switch",
            "accounts/delete",
            "accounts/login/start",
            "accounts/login/cancel",
            "orchestrator/config/get",
            "orchestrator/config/set",
        )) {
            assertTrue("Expected $method supported", full.supports(method))
        }

        val legacy = BackendCapabilities.fromReady(
            JSONObject("""{"ready":true,"instance":"codex","backend":"codex","capabilities":["agent_discovery"]}"""),
        )
        assertFalse(legacy.agentAccounts)
        assertFalse(legacy.orchestratorConfig)
        assertFalse(legacy.supports("accounts/list"))
        assertFalse(legacy.supports("orchestrator/config/get"))
    }

    @Test fun readChatAgentsParsesAdditiveAuthFieldsAndHandlesLegacyOmission() {
        val payload = JSONObject(
            """{
                "data": [
                    {
                        "id": "codex",
                        "label": "Codex",
                        "ready": true,
                        "auth_status": "authenticated",
                        "auth_summary": "ChatGPT",
                        "active_account_id": "work",
                        "active_account_label": "Work Seat",
                        "multi_account": true
                    },
                    {
                        "id": "antigravity",
                        "label": "Antigravity",
                        "ready": false,
                        "reason": null
                    }
                ]
            }""",
        )
        val parsed = readChatAgents(payload)
        assertEquals(2, parsed.size)
        assertEquals("authenticated", parsed[0].authStatus)
        assertEquals("ChatGPT", parsed[0].authSummary)
        assertEquals("work", parsed[0].activeAccountId)
        assertEquals("Work Seat", parsed[0].activeAccountLabel)
        assertTrue(parsed[0].multiAccount)

        assertFalse(parsed[1].ready)
        assertEquals("", parsed[1].reason)
        assertEquals("", parsed[1].authStatus)
        assertFalse(parsed[1].multiAccount)
    }

    @Test fun readAgentAccountSummariesAndSanitizesMalformedEntries() {
        val payload = JSONObject(
            """{
                "data": [
                    {
                        "agent": "codex",
                        "label": "Codex",
                        "multi_account": true,
                        "installed": true,
                        "ready": true,
                        "auth_status": "authenticated",
                        "auth_summary": "ChatGPT",
                        "active_account_id": "default",
                        "active_account_label": "Host default",
                        "accounts": [
                            {"id": "default", "label": "Host default", "active": true, "ready": true, "removable": false},
                            {"id": "second", "label": "Second Seat", "active": false, "ready": true, "removable": true},
                            {"id": "", "label": "Invalid empty"}
                        ]
                    },
                    {
                        "agent": "invalid agent!",
                        "label": "Bad"
                    }
                ]
            }""",
        )
        val list = readAgentAccountSummaries(payload)
        assertEquals(1, list.size)
        assertEquals("codex", list[0].agent)
        assertEquals(2, list[0].accounts.size)
        assertEquals("second", list[0].accounts[1].id)
        assertTrue(list[0].accounts[1].removable)
    }

    @Test fun readAccountLoginPromptValidatesHttpsAndUpdatesProgressEvents() {
        val device = readAccountLoginPrompt(
            JSONObject(
                """{
                    "login_id": "login_1",
                    "mode": "device_code",
                    "agent": "codex",
                    "account_id": "second",
                    "verification_url": "https://auth.openai.com/codex/device",
                    "user_code": "ABCD-EFGH",
                    "expires_in_sec": 900
                }""",
            ),
        )!!
        assertEquals("pending", device.status)
        assertEquals("https://auth.openai.com/codex/device", device.verificationUrl)
        assertEquals("ABCD-EFGH", device.userCode)

        // Non-matching login_id event must not overwrite current prompt.
        val ignored = applyAccountLoginUpdate(device, JSONObject("""{"login_id":"other","status":"failed"}"""))
        assertEquals("pending", ignored?.status)

        val completed = applyAccountLoginUpdate(device, JSONObject("""{"login_id":"login_1","agent":"codex","status":"completed"}"""))
        assertEquals("completed", completed?.status)

        // Unsafe or empty-host URLs are stripped defensively.
        val unsafeUrl = readAccountLoginPrompt(
            JSONObject("""{"login_id":"l2","mode":"device_code","agent":"codex","verification_url":"javascript:alert(1)"}"""),
        )!!
        assertEquals("", unsafeUrl.verificationUrl)

        val bareHttps = readAccountLoginPrompt(
            JSONObject("""{"login_id":"l3","mode":"device_code","agent":"codex","verification_url":"https://"}"""),
        )!!
        assertEquals("", bareHttps.verificationUrl)
    }

    @Test fun orchestratorConfigRoundTripAndEncoding() {
        val raw = JSONObject(
            """{
                "version": 1,
                "roles": [
                    {"role":"planner","agent":"claude","agent_label":"Claude Code","account_id":"default","account_label":"Host default","model":"claude-sonnet-4-6","effort":"high","ready":true},
                    {"role":"implementer","agent":"codex","agent_label":"Codex","account_id":"work","account_label":"Work","model":"gpt-5.4","effort":"xhigh","ready":true},
                    {"role":"reviewer","agent":"opencode","agent_label":"OpenCode","account_id":"cred_1","account_label":"Main","ready":true},
                    {"role":"deployer","agent":"codex","agent_label":"Codex","account_id":"default","account_label":"Host default","ready":false,"reason":"Signed out"}
                ],
                "worktree_isolation": true,
                "require_plan_approval": true,
                "require_deploy_approval": false,
                "reuse_role_threads": false,
                "soft_token_budget": 500000
            }""",
        )
        val parsed = readOrchestratorConfig(raw)!!
        assertEquals(4, parsed.roles.size)
        assertEquals("claude-sonnet-4-6", parsed.roles[0].model)
        assertEquals("high", parsed.roles[0].effort)
        assertTrue(parsed.worktreeIsolation)
        assertTrue(parsed.requirePlanApproval)
        assertFalse(parsed.requireDeployApproval)
        assertFalse(parsed.reuseRoleThreads)
        assertEquals(500_000L, parsed.softTokenBudget)
        assertFalse(parsed.roles[3].ready)
        assertEquals("Signed out", parsed.roles[3].reason)

        // Legacy omission defaults reuseRoleThreads=true and softTokenBudget=0.
        val legacyParsed = readOrchestratorConfig(
            JSONObject("""{"version":1,"roles":[]}"""),
        )!!
        assertTrue(legacyParsed.reuseRoleThreads)
        assertEquals(0L, legacyParsed.softTokenBudget)

        val encoded = encodeOrchestratorConfigSetParams(
            roles = mapOf(
                "planner" to OrchestratorRoleDraft("claude", "default", model = "claude-sonnet-4-6", effort = "high"),
                "implementer" to OrchestratorRoleDraft("codex", "work", model = "gpt-5.4", effort = ""),
                "reviewer" to OrchestratorRoleDraft("opencode", "cred_1"),
                "deployer" to OrchestratorRoleDraft("bad id!", "x", model = "ignored"),
            ),
            worktreeIsolation = false,
            requirePlanApproval = true,
            requireDeployApproval = true,
            reuseRoleThreads = false,
            softTokenBudget = 1_000_000L,
            workspace = "/work/modex",
        )
        assertFalse(encoded.getBoolean("worktree_isolation"))
        assertFalse(encoded.getBoolean("reuse_role_threads"))
        assertEquals(1_000_000L, encoded.getLong("soft_token_budget"))
        assertEquals("/work/modex", encoded.getString("workspace"))
        val rolesObj = encoded.getJSONObject("roles")
        assertEquals("claude", rolesObj.getJSONObject("planner").getString("agent"))
        assertEquals("claude-sonnet-4-6", rolesObj.getJSONObject("planner").getString("model"))
        assertEquals("high", rolesObj.getJSONObject("planner").getString("effort"))
        assertEquals("work", rolesObj.getJSONObject("implementer").getString("account_id"))
        assertEquals("gpt-5.4", rolesObj.getJSONObject("implementer").getString("model"))
        assertFalse(rolesObj.getJSONObject("implementer").has("effort"))
        assertFalse(rolesObj.getJSONObject("reviewer").has("model"))
        assertFalse(rolesObj.has("deployer"))

        assertEquals("gpt-5.4 · High", formatRoleModelSummary("gpt-5.4", "high", ResolvedLanguage.EN))
        assertEquals("gpt-5.4 · Cao", formatRoleModelSummary("gpt-5.4", "high", ResolvedLanguage.VI))
        assertEquals("gpt-5.4", formatRoleModelSummary("gpt-5.4", "", ResolvedLanguage.EN))
        assertEquals("", formatRoleModelSummary("", "high", ResolvedLanguage.EN))
    }
}
