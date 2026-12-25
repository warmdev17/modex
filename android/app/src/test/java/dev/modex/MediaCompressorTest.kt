package dev.modex

import org.junit.Assert.assertEquals
import org.junit.Test

class MediaCompressorTest {
    @Test fun classifyMediaCompressionRespectsOriginalToggleGifAndThresholds() {
        assertEquals(
            MediaCompressionMode.IMAGE,
            classifyMediaCompression("screen.png", "image/png", 2_000_000L, sendOriginal = false),
        )
        assertEquals(
            MediaCompressionMode.IMAGE,
            classifyMediaCompression("photo.heic", "image/heic", 400_000L, sendOriginal = false),
        )
        assertEquals(
            MediaCompressionMode.NONE,
            classifyMediaCompression("small.jpg", "image/jpeg", 900_000L, sendOriginal = false),
        )
        assertEquals(
            MediaCompressionMode.NONE,
            classifyMediaCompression("anim.gif", "image/gif", 5_000_000L, sendOriginal = false),
        )
        assertEquals(
            MediaCompressionMode.VIDEO,
            classifyMediaCompression("bug.mp4", "video/mp4", 13_355_376L, sendOriginal = false),
        )
        assertEquals(
            MediaCompressionMode.VIDEO,
            classifyMediaCompression("medium.mp4", "video/mp4", 6_000_000L, sendOriginal = false),
        )
        assertEquals(
            MediaCompressionMode.NONE,
            classifyMediaCompression("short.mp4", "video/mp4", 3_000_000L, sendOriginal = false),
        )
        assertEquals(
            MediaCompressionMode.NONE,
            classifyMediaCompression("archive.zip", "application/zip", 40_000_000L, sendOriginal = false),
        )
        assertEquals(
            MediaCompressionMode.NONE,
            classifyMediaCompression("bug.mp4", "video/mp4", 60_000_000L, sendOriginal = true),
        )
        assertEquals(
            MediaCompressionMode.NONE,
            classifyMediaCompression("screen.png", "image/png", 8_000_000L, sendOriginal = true),
        )
    }

    @Test fun scaledImageDimensionsPreservesAspectRatioWithoutUpscaling() {
        assertEquals(1080 to 2414, scaledImageDimensions(1080, 2414, maxLongEdge = 2414))
        assertEquals(916 to 2048, scaledImageDimensions(1080, 2414, maxLongEdge = 2048))
        assertEquals(800 to 600, scaledImageDimensions(800, 600, maxLongEdge = 2048))
        assertEquals(2048 to 1024, scaledImageDimensions(4096, 2048, maxLongEdge = 2048))
    }

    @Test fun videoTargetHeightPreservesPortraitSharpnessAndCapsShortSide() {
        assertEquals(1608, videoTargetHeight(1080, 2414, rotationDegrees = 0))
        assertEquals(720, videoTargetHeight(1920, 1080, rotationDegrees = 0))
        assertEquals(1280, videoTargetHeight(1920, 1080, rotationDegrees = 90))
        assertEquals(null, videoTargetHeight(720, 1608, rotationDegrees = 0))
    }

    @Test fun replaceExtensionUpdatesCleanly() {
        assertEquals("clip.mp4", replaceExtension("clip.mov", "mp4"))
        assertEquals("shot.jpg", replaceExtension("shot.heic", ".jpg"))
        assertEquals("pasted.jpg", replaceExtension("pasted", "jpg"))
    }
}
