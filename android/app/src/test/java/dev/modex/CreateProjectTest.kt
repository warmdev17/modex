package dev.modex

import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class CreateProjectTest {
    @Test fun capabilitiesParseProjectInitAcrossUnifiedStandaloneAndLegacyHosts() {
        val unified = BackendCapabilities.fromReady(JSONObject("""{
            "ready":true,"instance":"u1","backend":"codex",
            "capabilities":["projects","project_deletion","project_init","runtime_routing"]
        }"""))
        assertTrue(unified.projects)
        assertTrue(unified.projectCreation)
        assertTrue(unified.projectDeletion)
        assertTrue(unified.projectInit)

        val standaloneOc = BackendCapabilities.fromReady(JSONObject("""{
            "ready":true,"instance":"o1","backend":"opencode",
            "capabilities":["projects_read","projects","project_deletion","project_init","session_status","plan_mode","native_commands"]
        }"""))
        assertTrue(standaloneOc.projects)
        assertTrue(standaloneOc.projectCreation)
        assertTrue(standaloneOc.projectDeletion)
        assertTrue(standaloneOc.projectInit)
        assertTrue(standaloneOc.supports("projects/create"))
        assertTrue(standaloneOc.supports("projects/delete"))

        val legacy61 = BackendCapabilities.fromReady(JSONObject("""{
            "ready":true,"instance":"old","backend":"codex",
            "capabilities":["projects","project_deletion","runtime_routing"]
        }"""))
        assertTrue(legacy61.projects)
        assertTrue(legacy61.projectCreation)
        assertFalse(legacy61.projectInit)
    }

    @Test fun slugifyFolderNameHandlesSpacesPunctuationUnicodeAndSpecialNames() {
        assertEquals("checkpoint-demo", slugifyFolderName("Checkpoint Demo"))
        assertEquals("my-app-v2", slugifyFolderName("  My___App!! (v2)  "))
        assertEquals("du-an-moi", slugifyFolderName("Dự án mới"))
        assertEquals("", slugifyFolderName("..."))
        assertEquals("", slugifyFolderName("   /\\   "))
        assertEquals("a".repeat(100), slugifyFolderName("a".repeat(140)))
    }

    @Test fun joinRemotePathNormalizesSlashesAndTilde() {
        assertEquals("/home/dev/Workspace/demo", joinRemotePath("/home/dev/Workspace", "demo"))
        assertEquals("/home/dev/Workspace/demo", joinRemotePath("/home/dev/Workspace/", "demo"))
        assertEquals("~/demo", joinRemotePath("~", "demo"))
        assertEquals("~/labs/demo", joinRemotePath("~/labs/", "demo"))
        assertEquals("/demo", joinRemotePath("/", "demo"))
        assertEquals("""C:\work\demo""", joinRemotePath("""C:\work\""", "demo"))
        assertEquals("C:/work/demo", joinRemotePath("C:/work/", "demo"))
    }

    @Test fun validRemoteProjectPathEnforcesSafetyGuards() {
        assertTrue(validRemoteProjectPath("/home/dev/Workspace/demo"))
        assertTrue(validRemoteProjectPath("/tmp/demo"))
        assertTrue(validRemoteProjectPath("~/Workspace/demo"))
        assertTrue(validRemoteProjectPath("""C:\Users\alice\Workspace\demo"""))
        assertTrue(validRemoteProjectPath("D:/work/demo"))
        assertFalse(validRemoteProjectPath(""))
        assertFalse(validRemoteProjectPath("/"))
        assertFalse(validRemoteProjectPath("""C:\"""))
        assertFalse(validRemoteProjectPath("C:/"))
        assertFalse(validRemoteProjectPath("""\\server\share\demo"""))
        assertFalse(validRemoteProjectPath("~"))
        assertFalse(validRemoteProjectPath("~/"))
        assertFalse(validRemoteProjectPath("relative/demo"))
        assertFalse(validRemoteProjectPath("/home/dev/../etc/demo"))
        assertFalse(validRemoteProjectPath("~/../etc/demo"))
        assertFalse(validRemoteProjectPath("~root/demo"))
        assertFalse(validRemoteProjectPath("/tmp/bad\nname"))
    }

    @Test fun createProjectParamsGatesInitFlagsByCapability() {
        val modern = createProjectParams(
            name = " Demo ",
            workspace = "/home/dev/Workspace/demo",
            idempotencyKey = "key-1",
            createDir = true,
            initGit = true,
            supportsProjectInit = true,
        )
        assertEquals("Demo", modern.getString("name"))
        assertEquals("/home/dev/Workspace/demo", modern.getString("workspace"))
        assertEquals("key-1", modern.getString("idempotency_key"))
        assertTrue(modern.getBoolean("create_dir"))
        assertTrue(modern.getBoolean("init_git"))

        val legacy = createProjectParams(
            name = " Demo ",
            workspace = "/home/dev/Workspace/demo",
            idempotencyKey = "key-1",
            createDir = true,
            initGit = true,
            supportsProjectInit = false,
        )
        assertFalse(legacy.has("create_dir"))
        assertFalse(legacy.has("init_git"))
    }

    @Test fun explainHostRejectionSurfacesActionableProjectErrorsWithoutCodexReference() {
        val perm = explainHostRejection("projects/create", "permission denied: cannot create folder without elevated privileges")
        assertTrue(perm.contains("Permission denied", ignoreCase = true))
        assertFalse(perm.contains("Codex", ignoreCase = true))

        val exists = explainHostRejection("projects/create", "folder already exists; choose another name or switch to Existing folder")
        assertTrue(exists.contains("already exists", ignoreCase = true))

        val dup = explainHostRejection("projects/create", "project already exists for this folder")
        assertTrue(dup.contains("already registered", ignoreCase = true))

        val fallbackCreate = explainHostRejection("projects/create", "some unknown failure")
        assertFalse(fallbackCreate.contains("Codex", ignoreCase = true))

        val busyDelete = explainHostRejection("projects/delete", "stop active conversations in this project before deleting it")
        assertTrue(busyDelete.contains("Stop active conversations", ignoreCase = true))

        val forkDelete = explainHostRejection("projects/delete", "could not delete 1 project conversation(s): Codex request failed: thread_has_dependents")
        assertTrue(forkDelete.contains("fork", ignoreCase = true))

        val fallbackDelete = explainHostRejection("projects/delete", "some unknown failure")
        assertFalse(fallbackDelete.contains("Codex", ignoreCase = true))
    }

    @Test fun createProjectSheetStaysMountedAcrossReconnectCapabilityReset() {
        // Closed stays closed.
        assertFalse(shouldKeepCreateProjectSheetOpen(sheetOpen = false, connected = true, connecting = false, reconnecting = false, projectInit = true))
        // Open on modern host stays open.
        assertTrue(shouldKeepCreateProjectSheetOpen(sheetOpen = true, connected = true, connecting = false, reconnecting = false, projectInit = true))
        // Transient drop + auto-reconnect resets backendCapabilities to LegacyCodex (projectInit=false): MUST stay mounted!
        assertTrue(shouldKeepCreateProjectSheetOpen(sheetOpen = true, connected = false, connecting = false, reconnecting = false, projectInit = false))
        assertTrue(shouldKeepCreateProjectSheetOpen(sheetOpen = true, connected = false, connecting = true, reconnecting = true, projectInit = false))
        // Only dismiss when settled connected on a genuinely legacy host without project_init.
        assertFalse(shouldKeepCreateProjectSheetOpen(sheetOpen = true, connected = true, connecting = false, reconnecting = false, projectInit = false))
    }
}
