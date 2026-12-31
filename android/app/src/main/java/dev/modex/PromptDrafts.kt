package dev.modex

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONObject

internal data class PromptDraft(val text: String = "", val references: List<PromptReference> = emptyList())

internal class PromptDrafts(
    private val loadFn: () -> JSONObject?,
    private val saveFn: (JSONObject) -> Unit,
    private val clearFn: () -> Unit,
    private val scope: CoroutineScope,
) {
    internal constructor(store: SavedHost, scope: CoroutineScope) : this(
        loadFn = { store.load() },
        saveFn = { store.save(it) },
        clearFn = { store.clear() },
        scope = scope,
    )

    private val writeDispatcher = Dispatchers.IO.limitedParallelism(1)
    private var job: Job? = null
    private var writable = true
    @Volatile private var revision = 0L
    @Volatile private var savedRevision = 0L
    var error by mutableStateOf("")
        private set
    var externalRevision by mutableLongStateOf(0L)
        private set

    private var drafts by mutableStateOf(load())

    private fun load(): Map<String, PromptDraft> = try {
        val data = loadFn()
        buildMap {
            if (data != null) for (thread in data.keys()) {
                val draft = data.getJSONObject(thread)
                val text = draft.optString("text")
                val refs = readReferenceDraft(draft.optString("references"))
                if (text.isNotEmpty() || refs.isNotEmpty()) put(thread, PromptDraft(text, refs))
            }
        }
    } catch (_: Exception) {
        writable = false
        error = "Could not unlock saved drafts on this device."
        emptyMap()
    }

    operator fun get(thread: String): PromptDraft? = drafts[thread]

    fun update(thread: String, draft: PromptDraft) {
        val next = draft.takeIf { it.text.isNotEmpty() || it.references.isNotEmpty() }
        if (drafts[thread] == next) return
        drafts = if (next == null) drafts - thread else drafts + (thread to next)
        val requested = ++revision
        if (!writable) return
        job?.cancel()
        job = scope.launch {
            delay(200)
            val snapshot = drafts
            val success = withContext(writeDispatcher + NonCancellable) { write(snapshot, requested) }
            if (requested == revision) showResult(success)
        }
    }

    fun clearExternally(thread: String) {
        update(thread, PromptDraft())
        externalRevision++
    }

    fun restoreExternally(thread: String, draft: PromptDraft) {
        update(thread, draft)
        externalRevision++
    }

    fun flush() {
        if (!writable || savedRevision == revision) return
        job?.cancel()
        showResult(write(drafts, revision))
    }

    fun flushAsync() {
        if (!writable || savedRevision == revision) return
        job?.cancel()
        val snapshot = drafts
        val requested = revision
        job = scope.launch {
            val success = withContext(writeDispatcher + NonCancellable) { write(snapshot, requested) }
            if (requested == revision) showResult(success)
        }
    }

    fun clear() {
        job?.cancel()
        drafts = emptyMap()
        val requested = ++revision
        val success = synchronized(this) {
            try {
                clearFn()
                savedRevision = requested
                true
            } catch (_: Exception) {
                false
            }
        }
        writable = success
        externalRevision++
        showResult(success)
    }

    @Synchronized
    private fun write(snapshot: Map<String, PromptDraft>, requested: Long): Boolean {
        if (requested != revision || requested == savedRevision) return true
        return try {
            saveFn(JSONObject().apply {
                snapshot.forEach { (thread, draft) ->
                    put(thread, JSONObject().put("text", draft.text).put("references", referenceDraftJson(draft.references)))
                }
            })
            savedRevision = requested
            true
        } catch (_: Exception) {
            false
        }
    }

    private fun showResult(success: Boolean) {
        error = if (success) "" else "Could not save drafts on this device."
    }

    fun clearError() {
        if (error.isNotEmpty()) error = ""
    }
}
