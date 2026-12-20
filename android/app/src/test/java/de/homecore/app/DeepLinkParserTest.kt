package de.homecore.app

import de.homecore.app.data.*
import de.homecore.app.push.*
import org.junit.Assert.*
import org.junit.Test

class DeepLinkParserTest {
    @Test fun routesOnlyKnownDestinations() {
        assertEquals(Destination.Calendar("a-123"), DeepLinkParser.parse("homecore://calendar/event/a-123"))
        assertNull(DeepLinkParser.parse("homecore://calendar/event/a%2Fb"))
        assertEquals(Destination.Mail("a-123"), DeepLinkParser.parse("homecore://mail/msg/a-123"))
        assertEquals(Destination.Approvals(), DeepLinkParser.parse("homecore://approvals"))
        assertEquals(Destination.Approvals("42"), DeepLinkParser.parse("homecore://approvals/42"))
    }

    @Test fun rejectsAmbiguousPathsAndCommands() {
        listOf(null, "https://mail/msg/1", "homecore://mail/msg/", "homecore://mail/msg/../1",
            "homecore://mail/msg/a%2Fb", "homecore://approvals/42?approve=true",
            "homecore://approvals/42/reject").forEach { assertNull(DeepLinkParser.parse(it)) }
    }

    @Test fun requiresTrustedOriginForModules() {
        val origin = serverOrigin("https://homecore.example.ts.net:8443")
        assertEquals("https://homecore.example.ts.net:8443/m/calendar", origin.moduleUrl("/m/calendar").toString())
        listOf("//other", "https://other", "/\\other", "javascript:alert(1)").forEach {
            assertNull(origin.moduleUrl(it))
        }
        listOf("http://server", "https://user:pass@server", "https://server/token").forEach {
            assertTrue(runCatching { serverOrigin(it) }.isFailure)
        }
    }
}
