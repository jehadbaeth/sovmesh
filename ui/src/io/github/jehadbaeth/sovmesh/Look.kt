package io.github.jehadbaeth.sovmesh

import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalLayoutDirection
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.LayoutDirection
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.em
import androidx.compose.ui.unit.sp

// One look for all apps: a green tinted ground, white cards on it, and one dark
// green place for the picture of the mesh.

private val Light = lightColorScheme(
    primary = Color(0xFF0C7A5F), onPrimary = Color.White, primaryContainer = Color(0xFFD3E8E0), onPrimaryContainer = Color(0xFF07382B),
    secondary = Color(0xFF2F6B59), tertiary = Color(0xFF8A6210), secondaryContainer = Color(0xFFD3E8E0), onSecondaryContainer = Color(0xFF10231D), tertiaryContainer = Color(0xFFF6E4BF), onTertiaryContainer = Color(0xFF3B2A05),
    background = Color(0xFFEEF4F1), onBackground = Color(0xFF10231D), surface = Color(0xFFEEF4F1), onSurface = Color(0xFF10231D),
    surfaceVariant = Color(0xFFDFE9E4), onSurfaceVariant = Color(0xFF4C645B), outline = Color(0xFF7D948B), outlineVariant = Color(0xFFDCE6E1),
    surfaceContainerLowest = Color.White, surfaceContainerLow = Color.White, surfaceContainer = Color.White, surfaceContainerHigh = Color.White, surfaceContainerHighest = Color.White,
    error = Color(0xFFB3372B),
)

private val Dark = darkColorScheme(
    primary = Color(0xFF5FD3AD), onPrimary = Color(0xFF00382A), primaryContainer = Color(0xFF21423A), onPrimaryContainer = Color(0xFFCFEFE2),
    secondary = Color(0xFFA9D6C6), tertiary = Color(0xFFE6C27A), secondaryContainer = Color(0xFF21423A), onSecondaryContainer = Color(0xFFE4F1EC), tertiaryContainer = Color(0xFF4A3B17), onTertiaryContainer = Color(0xFFF6E4BF),
    background = Color(0xFF0F1A17), onBackground = Color(0xFFE4F1EC), surface = Color(0xFF0F1A17), onSurface = Color(0xFFE4F1EC),
    surfaceVariant = Color(0xFF2A3B35), onSurfaceVariant = Color(0xFF9DB6AD), outline = Color(0xFF6F897F), outlineVariant = Color(0xFF2A3B35),
    surfaceContainerLowest = Color(0xFF0B1412), surfaceContainerLow = Color(0xFF1A2924), surfaceContainer = Color(0xFF1A2924), surfaceContainerHigh = Color(0xFF1F302A), surfaceContainerHighest = Color(0xFF1A2924),
    error = Color(0xFFFF9C8F),
)

/** The usual letters with less air between them, and headings that look like headings. */
private val Letters = Typography().run {
    fun TextStyle.tight(em: Double, weight: FontWeight? = null) = copy(letterSpacing = em.em, fontWeight = weight ?: fontWeight)
    copy(
        headlineLarge = headlineLarge.tight(-0.02, FontWeight.Bold), headlineMedium = headlineMedium.tight(-0.02, FontWeight.Bold), headlineSmall = headlineSmall.tight(-0.015, FontWeight.Bold),
        titleLarge = titleLarge.tight(-0.01, FontWeight.SemiBold), titleMedium = titleMedium.tight(-0.005, FontWeight.SemiBold), titleSmall = titleSmall.tight(0.0, FontWeight.SemiBold),
        bodyLarge = bodyLarge.tight(0.0), bodyMedium = bodyMedium.tight(0.0), bodySmall = bodySmall.tight(0.0).copy(fontSize = 13.sp, lineHeight = 18.sp),
        labelLarge = labelLarge.tight(0.0, FontWeight.SemiBold), labelMedium = labelMedium.tight(0.0), labelSmall = labelSmall.tight(0.0),
    )
}

/** Arabic letters are joined, and any space between them tears the words apart. */
private val joined = Letters.run {
    fun TextStyle.whole() = copy(letterSpacing = 0.sp)
    Typography(
        displayLarge.whole(), displayMedium.whole(), displaySmall.whole(), headlineLarge.whole(), headlineMedium.whole(), headlineSmall.whole(),
        titleLarge.whole(), titleMedium.whole(), titleSmall.whole(), bodyLarge.whole(), bodyMedium.whole(), bodySmall.whole(),
        labelLarge.whole(), labelMedium.whole(), labelSmall.whole(),
    )
}

private val Corners = Shapes(small = RoundedCornerShape(10.dp), medium = RoundedCornerShape(18.dp), large = RoundedCornerShape(22.dp), extraLarge = RoundedCornerShape(26.dp))

/** True when the person told the system that things should not move. */
val LocalCalm = staticCompositionLocalOf { false }

@Composable
fun Look(dark: Boolean = isSystemInDarkTheme(), calm: Boolean = false, content: @Composable () -> Unit) =
    MaterialTheme(if (dark) Dark else Light, Corners, if (Words.rtl) joined else Letters) {
        CompositionLocalProvider(LocalCalm provides calm, LocalLayoutDirection provides if (Words.rtl) LayoutDirection.Rtl else LayoutDirection.Ltr, content = content)
    }
