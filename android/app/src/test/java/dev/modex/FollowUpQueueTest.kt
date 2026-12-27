package dev.modex

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class FollowUpQueueTest {
    private fun idleStatus(
        busy: Boolean = false,
        stopping: Boolean = false,
        error: String = "",
        hasPendingDecision: Boolean = false,
        hasActivePlan: Boolean = false,
        connected: Boolean = true,
        historyLoading: Boolean = false,
        steerSending: Boolean = false,
        modeChanging: Boolean = false,
        permissionsWorking: Boolean = false,
        planResponding: Boolean = false,
        optionsBlocked: Boolean = false,
    ) = FollowUpQueueStatus(
        busy = busy,
        stopping = stopping,
        error = error,
        hasPendingDecision = hasPendingDecision,
        hasActivePlan = hasActivePlan,
        connected = connected,
        historyLoading = historyLoading,
        steerSending = steerSending,
        modeChanging = modeChanging,
        permissionsWorking = permissionsWorking,
        planResponding = planResponding,
        optionsBlocked = optionsBlocked,
    )

    @Test
    fun enqueueTrimAndCapAtMax() {
        assertNull(enqueueFollowUp(ThreadFollowUpQueue(), "   \n  "))

        var queue = ThreadFollowUpQueue()
        for (i in 1..MAX_FOLLOW_UP_QUEUE) {
            val next = enqueueFollowUp(queue, "  msg $i  ", nowMs = i.toLong(), id = "id-$i")
            assertNotNull("Expected enqueue #$i to succeed", next)
            queue = next!!
        }
        assertEquals(MAX_FOLLOW_UP_QUEUE, queue.items.size)
        assertEquals("msg 1", queue.items.first().text)
        assertEquals("msg $MAX_FOLLOW_UP_QUEUE", queue.items.last().text)
        assertNull(enqueueFollowUp(queue, "overflow"))
    }

    @Test
    fun dequeueRemoveClearAndPauseTransitions() {
        var queue = ThreadFollowUpQueue()
        queue = enqueueFollowUp(queue, "first", 1L, "q1")!!
        queue = enqueueFollowUp(queue, "second", 2L, "q2")!!
        queue = enqueueFollowUp(queue, "third", 3L, "q3")!!

        val paused = setQueuePaused(queue, true)
        assertTrue(paused.paused)

        val (head, afterDequeue) = dequeueFollowUp(paused)
        assertEquals("q1", head?.id)
        assertEquals(listOf("q2", "q3"), afterDequeue.items.map { it.id })

        val afterRemove = removeFollowUp(afterDequeue, "q3")
        assertEquals(listOf("q2"), afterRemove.items.map { it.id })

        val reorderedBase = enqueueFollowUp(afterRemove, "fourth", 4L, "q4")!!
        val movedUp = moveFollowUp(reorderedBase, "q4", -1)
        assertEquals(listOf("q4", "q2"), movedUp.items.map { it.id })
        assertEquals(listOf("q4", "q2"), moveFollowUp(movedUp, "q4", -1).items.map { it.id })
        val movedDown = moveFollowUp(movedUp, "q4", 1)
        assertEquals(listOf("q2", "q4"), movedDown.items.map { it.id })
        assertEquals(listOf("q2", "q4"), moveFollowUp(movedDown, "q4", 1).items.map { it.id })

        val cleared = clearFollowUpQueue(afterRemove)
        assertTrue(cleared.items.isEmpty())
        assertFalse(cleared.paused)
        assertFalse(setQueuePaused(ThreadFollowUpQueue(), true).paused)
    }

    @Test
    fun pauseAndAutoDispatchSafetyGuards() {
        val queue = enqueueFollowUp(ThreadFollowUpQueue(), "next step", 10L, "q1")!!

        assertTrue(canAutoDispatchFollowUp(queue, idleStatus()))
        assertFalse(canAutoDispatchFollowUp(setQueuePaused(queue, true), idleStatus()))
        assertFalse(canAutoDispatchFollowUp(queue, idleStatus(busy = true)))
        assertFalse(canAutoDispatchFollowUp(queue, idleStatus(connected = false)))
        assertFalse(canAutoDispatchFollowUp(queue, idleStatus(historyLoading = true)))
        assertFalse(canAutoDispatchFollowUp(queue, idleStatus(steerSending = true)))
        assertFalse(canAutoDispatchFollowUp(queue, idleStatus(modeChanging = true)))
        assertFalse(canAutoDispatchFollowUp(queue, idleStatus(permissionsWorking = true)))
        assertFalse(canAutoDispatchFollowUp(queue, idleStatus(planResponding = true)))
        assertFalse(canAutoDispatchFollowUp(queue, idleStatus(optionsBlocked = true)))

        assertTrue(shouldPauseFollowUpQueueOnStatus(idleStatus(stopping = true)))
        assertTrue(shouldPauseFollowUpQueueOnStatus(idleStatus(error = "boom")))
        assertTrue(shouldPauseFollowUpQueueOnStatus(idleStatus(hasPendingDecision = true)))
        assertTrue(shouldPauseFollowUpQueueOnStatus(idleStatus(hasActivePlan = true)))
        assertFalse(shouldPauseFollowUpQueueOnStatus(idleStatus()))

        assertFalse(canAutoDispatchFollowUp(queue, idleStatus(stopping = true)))
        assertFalse(canAutoDispatchFollowUp(queue, idleStatus(error = "boom")))
        assertFalse(canAutoDispatchFollowUp(queue, idleStatus(hasPendingDecision = true)))
        assertFalse(canAutoDispatchFollowUp(queue, idleStatus(hasActivePlan = true)))
    }

    @Test
    fun enqueueSupportsAttachmentsOnlyAndSanitizesDuplicateOrOversizedLists() {
        val shot = Attachment("/tmp/shot.png", "shot.png", "image", 1200L)
        val attachmentOnly = enqueueFollowUp(ThreadFollowUpQueue(), "   ", nowMs = 5L, id = "att-only", attachments = listOf(shot))
        assertNotNull(attachmentOnly)
        assertEquals("", attachmentOnly!!.items.single().text)
        assertEquals(listOf(shot), attachmentOnly.items.single().attachments)

        val noisy = buildList {
            add(Attachment("  ", "empty.png", "image", 10L))
            add(Attachment("/tmp/a.png", "", "unknown", -5L, lineStart = 0, lineEnd = -2))
            add(Attachment("/tmp/a.png", "dup.png", "image", 99L))
            for (i in 1..(MAX_ATTACHMENTS + 3)) {
                add(Attachment("/tmp/f$i.txt", "f$i.txt", "file", i.toLong()))
            }
        }
        val queued = enqueueFollowUp(ThreadFollowUpQueue(), "inspect these", nowMs = 6L, id = "mixed", attachments = noisy)!!
        val saved = queued.items.single().attachments
        assertEquals(MAX_ATTACHMENTS, saved.size)
        assertEquals("/tmp/a.png", saved.first().path)
        assertEquals("a.png", saved.first().name)
        assertEquals("image", saved.first().kind)
        assertEquals(0L, saved.first().size)
        assertNull(saved.first().lineStart)
        assertNull(saved.first().lineEnd)
    }
}
