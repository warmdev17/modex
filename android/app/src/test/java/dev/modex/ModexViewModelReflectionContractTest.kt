package dev.modex

import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Test

class ModexViewModelReflectionContractTest {
    @Test fun androidTestBackingFieldsRemainDeclaredOnModexViewModel() {
        val requiredFields = listOf(
            "config",
            "historyCache",
            "journal",
            "key",
            "ownedThread",
            "pending",
            "sessions",
        )
        val vmClass = ModexViewModel::class.java
        for (name in requiredFields) {
            val field = vmClass.getDeclaredField(name)
            assertNotNull("Expected declared field '$name' on ModexViewModel", field)
        }
    }

    @Test fun androidTestMutableStateDelegatesRemainDeclaredOnModexViewModel() {
        val requiredDelegates = listOf(
            "backendCapabilities\$delegate",
            "connected\$delegate",
            "decisions\$delegate",
            "projectMembership\$delegate",
            "projects\$delegate",
            "selectedWorkspace\$delegate",
            "threadAgents\$delegate",
            "threads\$delegate",
            "titles\$delegate",
        )
        val vmClass = ModexViewModel::class.java
        for (name in requiredDelegates) {
            val field = vmClass.getDeclaredField(name)
            assertNotNull("Expected Compose state delegate field '$name' on ModexViewModel", field)
        }
    }

    @Test fun androidTestReflectedMethodsKeepUnmangledJvmNames() {
        val vmClass = ModexViewModel::class.java
        val apply = vmClass.getDeclaredMethod("apply", JSONObject::class.java)
        assertEquals("apply", apply.name)
        val invalidate = vmClass.getDeclaredMethod("invalidateSessionRequests")
        assertEquals("invalidateSessionRequests", invalidate.name)
        val persist = vmClass.getDeclaredMethod("persist")
        assertEquals("persist", persist.name)
    }
}
