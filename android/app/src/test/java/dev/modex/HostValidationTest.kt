package dev.modex

import com.jcraft.jsch.JSch
import com.jcraft.jsch.KeyPair
import java.io.ByteArrayOutputStream
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class HostValidationTest {
    private val pin = "SHA256:" + "A".repeat(43)

    @Test fun `valid host form preserves hostname and accepts IPv6`() {
        assertTrue(validateHostForm("server.example", "22", "dev", pin, "", "", true).isEmpty())
        assertTrue(validateHostForm("2001:db8::7", "65535", "dev", pin, "/opt/modex-host", "/var/lib/modex", true).isEmpty())
        assertTrue(validateHostForm(" server.example ", " 1 ", " dev ", " $pin ", " /opt/modex-host ", " /var/lib/modex ", true).isEmpty())
    }

    @Test fun `host form reports each invalid control`() {
        val errors = validateHostForm("bad host", "22oops", "", "SHA256:not-a-fingerprint", "relative/tool", "relative/state", false)

        assertEquals("Enter a hostname or IP address without spaces.", errors.host)
        assertEquals("Enter a port from 1 to 65535.", errors.port)
        assertEquals("Enter the SSH username.", errors.user)
        assertEquals("Paste the verified SHA256 fingerprint.", errors.pin)
        assertEquals("Use an absolute path or leave blank.", errors.binary)
        assertEquals("Use an absolute path or leave blank.", errors.state)
        assertEquals("Import an unencrypted SSH private key.", errors.key)
    }

    @Test fun `host form rejects port boundaries and unsafe host text`() {
        assertEquals("Enter a port from 1 to 65535.", validateHostForm("server.example", "0", "dev", pin, "", "", true).port)
        assertEquals("Enter a port from 1 to 65535.", validateHostForm("server.example", "65536", "dev", pin, "", "", true).port)
        assertEquals("Enter a hostname or IP address without spaces.", validateHostForm("bad\nhost", "22", "dev", pin, "", "", true).host)
    }

    @Test fun `rejected private key is zeroed before replacement`() {
        val rejected = "not a private key".toByteArray()

        assertEquals("Import a supported unencrypted SSH private key.", validateImportedKey(rejected))
        assertTrue(rejected.all { it == 0.toByte() })
    }

    @Test fun `valid unencrypted private key remains available for import`() {
        val pair = KeyPair.genKeyPair(JSch(), KeyPair.RSA, 1024)
        val bytes = ByteArrayOutputStream().also(pair::writePrivateKey).toByteArray()
        pair.dispose()

        assertNull(validateImportedKey(bytes))
        assertFalse(bytes.all { it == 0.toByte() })
        bytes.fill(0)
    }

    @Test fun `windows platform form validates local drive paths and rejects UNC and shell metacharacters`() {
        assertTrue(validateHostForm("192.168.1.20", "22", "alice", pin, "", "", true, platform = HostPlatform.WINDOWS).isEmpty())
        assertTrue(
            validateHostForm(
                "192.168.1.20",
                "22",
                "alice",
                pin,
                """C:\Program Files\Modex\modex-host.exe""",
                """C:\Users\alice\.local\state\modex-phone""",
                true,
                platform = HostPlatform.WINDOWS,
            ).isEmpty(),
        )
        assertTrue(validateHostForm("192.168.1.20", "22", "alice", pin, "", """D:\modex\state""", true).isEmpty())

        assertTrue(validateHostForm("192.168.1.20", "22", "alice", pin, """\\server\share\modex-host.exe""", "", true, platform = HostPlatform.WINDOWS).binary.isNotEmpty())
        assertTrue(validateHostForm("192.168.1.20", "22", "alice", pin, "/usr/bin/modex-host", "", true, platform = HostPlatform.WINDOWS).binary.isNotEmpty())
        assertTrue(validateHostForm("192.168.1.20", "22", "alice", pin, "", """C:\state;rm""", true, platform = HostPlatform.WINDOWS).state.isNotEmpty())
        assertTrue(validateHostForm("192.168.1.20", "22", "alice", pin, """C:\ProgramFiles\@{bad}.exe""", "", true, platform = HostPlatform.WINDOWS).binary.isNotEmpty())
        assertTrue(windowsBinaryNeedsQuote("""C:\ProgramFiles(x86)\Modex\modex-host.exe"""))
        assertTrue(windowsBinaryNeedsQuote("""C:\dir,name\modex-host.exe"""))
        assertFalse(windowsBinaryNeedsQuote("""C:\Users\alice\.local\bin\modex-host.exe"""))

        val legacyWin = Connection("10.0.0.2", 22, "alice", pin, "", """D:\modex\state""")
        assertEquals(HostPlatform.WINDOWS, legacyWin.effectivePlatform())
    }
}
