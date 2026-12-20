package de.homecore.app

import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.unit.dp
import de.homecore.app.data.wire
import de.homecore.app.ui.theme.*
import kotlinx.serialization.json.jsonObject
import org.junit.Assert.*
import org.junit.Test

class SkinParserTest {
    private fun parse(json: String) = SkinParser.parse(wire.parseToJsonElement(json).jsonObject)

    @Test fun defaultMatchesMaster() {
        val skin = parse("{}")
        assertFalse(skin.light)
        assertEquals(0xff0c1316.toInt(), skin.colors.surfaceBase.toArgb())
        assertEquals(0xff55d39a.toInt(), skin.colors.accent.toArgb())
        assertEquals(12.dp, skin.gap)
        assertEquals(MobileNav.BAR, skin.mobileNav)
    }

    @Test fun honorsActionEmphasisWithSafeDefaults() {
        val skin = parse("""{"active_skin":{"actions":{"primary":{"emphasis":"outline"},
            "positive":{"emphasis":"ghost"},"danger_mild":{"emphasis":"bad"}}}}""")
        assertEquals("outline", skin.emphasis(IntentStyle.Primary))
        assertEquals("ghost", skin.emphasis(IntentStyle.Positive))
        assertEquals("outline", skin.emphasis(IntentStyle.DangerMild))
    }

    @Test fun lightRequestUsesDarkOnlySkin() {
        val skin = parse("""{"active_scheme":"light","active_skin":{
            "schemes":{"dark":{"roles":{"accent":"#abcdef"}}}}}""")
        assertFalse(skin.light)
        assertEquals(0xffabcdef.toInt(), skin.colors.accent.toArgb())
    }

    @Test fun appliesOnlySelectedSchemeAndGenericLayout() {
        val skin = parse("""{"active_scheme":"light","active_skin":{
            "schema_version":1,"layout":{"density":"compact","mobile_nav":"floating-pill"},
            "shape":{"radius_profile":"sharp"},
            "schemes":{"light":{"text":{"default":"#112233"},"surfaces":{"base":"#fefefe"},
                "roles":{"accent":"#121212","category_palette":["#123456","#abcdef","#ffffff","#123456"]}},
                "dark":{"roles":{"accent":"#678900"}}}}}""")
        assertTrue(skin.light)
        assertEquals(0xff112233.toInt(), skin.colors.text.toArgb())
        assertEquals(0xfffefefe.toInt(), skin.colors.surfaceBase.toArgb())
        assertEquals(0xff121212.toInt(), skin.colors.accent.toArgb())
        assertEquals(4, skin.colors.palette.size)
        assertEquals(MobileNav.PILL, skin.mobileNav)
        assertEquals(8.dp, skin.gap)
        assertEquals(HomeCoreSkin(radius = "sharp").shapes, skin.shapes)
    }

    @Test fun invalidColorsAndUnknownVersionsFallBack() {
        val skin = parse("""{"active_skin":{"default_scheme":"light","layout":{"mobile_nav":"drawer-only"},
          "schemes":{"light":{"roles":{"accent":"red","category_palette":["bad"]}}}}}""")
        assertEquals(0xff0d6b4f.toInt(), skin.colors.accent.toArgb())
        assertEquals(MobileNav.DRAWER, skin.mobileNav)
        assertEquals(7, skin.colors.palette.size)
        assertEquals(MobileNav.BAR, parse("""{"active_skin":{"schema_version":2,
          "layout":{"mobile_nav":"drawer-only"}}}""").mobileNav)
    }
}
