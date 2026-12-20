package de.homecore.app.ui.theme

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.layout.RowScope
import androidx.compose.ui.Modifier
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.luminance
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import de.homecore.app.data.obj
import de.homecore.app.data.string
import kotlinx.serialization.json.*

private val hex = Regex("#[0-9a-fA-F]{6}")
fun color(value: String?): Color? = value?.takeIf(hex::matches)?.let { Color(0xff000000L or it.drop(1).toLong(16)) }

class HomeCoreColors(private val light: Boolean, private val overrides: JsonObject? = null) {
    private fun token(group: String, key: String) = color(overrides?.obj(group)?.string(key))
    private fun pair(dark: Long, day: Long) = Color(if (light) day else dark)
    val surfaceBase = token("surfaces", "base") ?: pair(0xff0c1316, 0xffeef2ed)
    val surfaceBar = token("surfaces", "bar") ?: pair(0xff101a1e, 0xfff7f9f6)
    val surfacePanel = token("surfaces", "panel") ?: pair(0xff162125, 0xffffffff)
    val surfaceRaised = token("surfaces", "raised") ?: pair(0xff1b292e, 0xfff2f5f1)
    val surfaceHover = token("surfaces", "hover") ?: pair(0xff213338, 0xffe6ede7)
    val surfaceSelected = token("surfaces", "selected") ?: pair(0xff20372f, 0xffd9ede1)
    val border = token("borders", "default") ?: pair(0xff384b50, 0xffc3d0c8)
    val borderStrong = token("borders", "strong") ?: pair(0xff637d7d, 0xff7c9488)
    val scrollbar = pair(0xff58716f, 0xff79938a)
    val textStrong = token("text", "strong") ?: pair(0xffffffff, 0xff0d241e)
    val text = token("text", "default") ?: pair(0xffeef3f1, 0xff1a352e)
    val textBody = text
    val textMuted = token("text", "muted") ?: pair(0xffa5b7b1, 0xff425c54)
    val textSubtle = textMuted
    val accent = token("roles", "accent") ?: pair(0xff55d39a, 0xff0d6b4f)
    val onAccent = ink(accent)
    val accentWash = surfaceSelected
    val hueGreen = pair(0xff55d39a, 0xff0d6b4f)
    val hueBlue = pair(0xff7ec8ff, 0xff165c96)
    val huePurple = pair(0xffc7a6ff, 0xff593b9c)
    val hueGold = pair(0xfff5c469, 0xff8c5206)
    val hueRose = pair(0xffff8fb1, 0xff9c2855)
    val hueCyan = pair(0xff63e0d8, 0xff0c6770)
    val huePeach = pair(0xffffb38a, 0xff9e4816)
    val success = token("roles", "positive") ?: hueGreen
    val warning = token("roles", "warning") ?: hueGold
    val danger = token("roles", "danger") ?: pair(0xffff8c8c, 0xffa62b2b)
    val ai = token("roles", "ai") ?: huePurple
    val info = token("roles", "info") ?: hueBlue
    val palette = (overrides?.obj("roles")?.get("category_palette") as? JsonArray)
        ?.takeIf { it.size in 4..12 }?.map { color((it as? JsonPrimitive)?.contentOrNull) }
        ?.takeIf { null !in it }?.filterNotNull()
        ?: listOf(hueBlue, huePurple, huePeach, hueGreen, hueRose, hueCyan, hueGold)
    val tintFill = if (light) .09f else .13f
    val tintBorder = if (light) .30f else .34f
    val markBg = pair(0xffffe197, 0xffffdc7a)
    val markText = pair(0xff352007, 0xff342303)
    val profileBg = Color(0xffffcfaa)
    val profileText = Color(0xff62311c)
    val shadow = pair(0x77000000, 0x26192e28)
    val scrim = pair(0xaf03090b, 0x70142922)
}

object HomeCoreType {
    private fun style(size: Int, leading: Float = 1.45f, weight: FontWeight = FontWeight.Normal, tracking: Float = 0f) =
        TextStyle(fontSize = size.sp, lineHeight = (size * leading).sp, fontWeight = weight,
            letterSpacing = (tracking * size).sp, fontFeatureSettings = "tnum")
    private fun heading(size: Int) = style(size, 1.25f, FontWeight.SemiBold, if (size >= 20) -.02f else -.01f)
    val caption = style(12, weight = FontWeight.Medium)
    val meta = style(13)
    val body = style(14)
    val reading = style(15, 1.6f)
    val titleSm = heading(16)
    val title = heading(18)
    val titleLg = heading(20)
    val headline = heading(22)
    val displaySm = heading(24)
    val display = heading(28)
    val typography = Typography(labelMedium = caption, bodySmall = meta, bodyMedium = body,
        bodyLarge = reading, titleSmall = titleSm, titleMedium = title, titleLarge = titleLg,
        headlineSmall = headline, headlineMedium = displaySm, headlineLarge = display)
}

object HomeCoreSpace {
    val s1 = 4.dp
    val s2 = 8.dp
    val s3 = 12.dp
    val s4 = 16.dp
    val s5 = 20.dp
    val s6 = 24.dp
    val header = 56.dp
    val pill = RoundedCornerShape(999.dp)
}

enum class MobileNav { BAR, PILL, DRAWER }

enum class IntentStyle(val key: String, val fallback: String) {
    Primary("primary", "solid"), Positive("positive", "tinted"), DangerMild("danger_mild", "outline")
}

private fun ink(tone: Color) = if (tone.luminance() > .179f) Color.Black else Color.White

@Composable
fun ActionButton(onClick: () -> Unit, modifier: Modifier = Modifier, enabled: Boolean = true,
                 intent: IntentStyle = IntentStyle.Primary, content: @Composable RowScope.() -> Unit) {
    val skin = LocalSkin.current
    val tone = when (intent) {
        IntentStyle.Primary -> skin.colors.accent
        IntentStyle.Positive -> skin.colors.success
        IntentStyle.DangerMild -> skin.colors.danger
    }
    val style = skin.emphasis(intent)
    val fill = when (style) {
        "solid" -> tone
        "tinted" -> tone.copy(alpha = .14f)
        else -> Color.Transparent
    }
    Button(onClick, modifier, enabled = enabled, shape = MaterialTheme.shapes.small,
        colors = ButtonDefaults.buttonColors(containerColor = fill,
            contentColor = if (style == "solid") ink(tone) else tone),
        border = if (style == "outline") BorderStroke(1.dp, tone) else null, content = content)
}

class HomeCoreSkin(
    val light: Boolean = false,
    val colors: HomeCoreColors = HomeCoreColors(light),
    val mobileNav: MobileNav = MobileNav.BAR,
    density: String? = null,
    private val radius: String? = null,
    private val actions: JsonObject? = null,
) {
    fun emphasis(intent: IntentStyle) = actions?.obj(intent.key)?.string("emphasis")
        ?.takeIf { it in setOf("solid", "tinted", "outline", "ghost") } ?: intent.fallback
    val gap = when (density) {
        "compact" -> HomeCoreSpace.s2
        "comfortable" -> HomeCoreSpace.s4
        else -> HomeCoreSpace.s3
    }
    private fun shape(dp: Int) = RoundedCornerShape(when (radius) {
        "sharp" -> 0
        "subtle" -> dp / 2
        "pill" -> 999
        else -> dp
    }.dp)
    val shapes = Shapes(shape(5), shape(8), shape(12), shape(16), shape(16))
}

object SkinParser {
    fun parse(manifest: JsonObject): HomeCoreSkin {
        val active = manifest.obj("active_skin")
        val skin = (active?.obj("manifest") ?: active)?.takeIf {
            it.string("schema_version") in listOf(null, "1")
        }
        val light = (manifest.string("active_scheme") ?: skin?.string("default_scheme")) == "light" &&
            skin?.obj("schemes")?.obj("light") != null
        val scheme = skin?.obj("schemes")?.obj(if (light) "light" else "dark")
        val layout = skin?.obj("layout")
        val nav = when (layout?.string("mobile_nav")) {
            "drawer-only" -> MobileNav.DRAWER
            "floating-pill" -> MobileNav.PILL
            else -> MobileNav.BAR
        }
        return HomeCoreSkin(light, HomeCoreColors(light, scheme), nav,
            layout?.string("density"), skin?.obj("shape")?.string("radius_profile"), skin?.obj("actions"))
    }
}

val LocalSkin = staticCompositionLocalOf { HomeCoreSkin() }

@Composable
fun HomeCoreTheme(skin: HomeCoreSkin, content: @Composable () -> Unit) {
    val c = skin.colors
    val scheme = (if (skin.light) lightColorScheme() else darkColorScheme()).copy(
        primary = c.accent, onPrimary = c.onAccent, secondary = c.info, error = c.danger,
        primaryContainer = c.accentWash, onPrimaryContainer = c.accent,
        secondaryContainer = c.surfaceSelected, onSecondaryContainer = c.accent,
        background = c.surfaceBase, onBackground = c.text, surface = c.surfacePanel,
        onSurface = c.text, surfaceVariant = c.surfaceRaised, onSurfaceVariant = c.textMuted,
        surfaceContainer = c.surfacePanel, surfaceContainerLow = c.surfacePanel,
        surfaceContainerHigh = c.surfaceRaised, surfaceContainerHighest = c.surfaceHover,
        outline = c.borderStrong, outlineVariant = c.border, scrim = c.scrim,
    )
    CompositionLocalProvider(LocalSkin provides skin) {
        MaterialTheme(colorScheme = scheme, typography = HomeCoreType.typography, shapes = skin.shapes, content = content)
    }
}
