package dev.modex

import androidx.compose.ui.graphics.Color
import java.util.Locale
import kotlin.math.abs
import kotlin.math.max
import kotlin.math.min

internal data class ModexThemeSpec(
    val id: String,
    val nameEn: String,
    val nameVi: String,
    val subtitleEn: String,
    val subtitleVi: String,
    val palette: ModexPalette,
    val syntax: SyntaxPalette,
)

internal data class AccentPreset(
    val id: String,
    val nameEn: String,
    val nameVi: String,
    val darkColor: Color,
    val lightColor: Color,
)

private fun buildTheme(
    id: String,
    nameEn: String,
    nameVi: String,
    subtitleEn: String,
    subtitleVi: String,
    isDark: Boolean,
    base: Long,
    mantle: Long,
    crust: Long,
    surface: Long,
    overlay: Long,
    hairline: Long,
    text: Long,
    subtext: Long,
    accent: Long,
    planAccent: Long,
    danger: Long,
    success: Long,
    warning: Long,
    caution: Long,
    keyword: Long,
    string: Long,
    number: Long,
    comment: Long,
    type: Long,
    diffAdd: Long,
    diffDel: Long,
    diffHunk: Long,
    function: Long,
    annotation: Long,
    operator: Long,
): ModexThemeSpec {
    val addColor = Color(diffAdd)
    val delColor = Color(diffDel)
    val alphaBg = if (isDark) 0.16f else 0.14f
    val accentColor = Color(accent)
    val palette = ModexPalette(
        id = id,
        name = nameEn,
        isDark = isDark,
        base = Color(base),
        mantle = Color(mantle),
        crust = Color(crust),
        surface = Color(surface),
        overlay = Color(overlay),
        hairline = Color(hairline),
        text = Color(text),
        subtext = Color(subtext),
        accent = accentColor,
        planAccent = Color(planAccent),
        danger = Color(danger),
        success = Color(success),
        warning = Color(warning),
        caution = Color(caution),
        diffAddBg = addColor.copy(alpha = alphaBg),
        diffDelBg = delColor.copy(alpha = alphaBg),
        onAccent = contrastInkFor(accentColor),
    )
    val syntax = SyntaxPalette(
        id = id,
        name = nameEn,
        keyword = Color(keyword),
        string = Color(string),
        number = Color(number),
        comment = Color(comment),
        type = Color(type),
        diffAdd = addColor,
        diffDel = delColor,
        diffHunk = Color(diffHunk),
        function = Color(function),
        annotation = Color(annotation),
        operator = Color(operator),
    )
    return ModexThemeSpec(
        id = id,
        nameEn = nameEn,
        nameVi = nameVi,
        subtitleEn = subtitleEn,
        subtitleVi = subtitleVi,
        palette = palette,
        syntax = syntax,
    )
}

internal val MODEX_THEMES: List<ModexThemeSpec> = listOf(
    // --- 12 Dark Themes ---
    ModexThemeSpec(
        id = "catppuccin-mocha",
        nameEn = "Catppuccin Mocha",
        nameVi = "Catppuccin Mocha",
        subtitleEn = "Default soothing dark slate",
        subtitleVi = "Nền tối dịu mắt mặc định",
        palette = CatppuccinMochaPalette,
        syntax = CatppuccinMochaSyntax,
    ),
    buildTheme(
        id = "github-dark",
        nameEn = "GitHub Dark",
        nameVi = "GitHub Dark",
        subtitleEn = "GitHub dark canvas & crisp blue",
        subtitleVi = "Nền tối GitHub sắc xanh rõ nét",
        isDark = true,
        base = 0xFF0D1117, mantle = 0xFF161B22, crust = 0xFF090C10, surface = 0xFF21262D,
        overlay = 0xFF484F58, hairline = 0xFF30363D, text = 0xFFF0F6FC, subtext = 0xFF9198A1,
        accent = 0xFF58A6FF, planAccent = 0xFFF778BA,
        danger = 0xFFFF7B72, success = 0xFF56D364, warning = 0xFFE3B341, caution = 0xFFFFA657,
        keyword = 0xFFFF7B72, string = 0xFFA5D6FF, number = 0xFF79C0FF, comment = 0xFF8B949E,
        type = 0xFFFFA657, diffAdd = 0xFF56D364, diffDel = 0xFFFF7B72, diffHunk = 0xFFD2A8FF,
        function = 0xFFD2A8FF, annotation = 0xFFF778BA, operator = 0xFF79C0FF,
    ),
    buildTheme(
        id = "vscode-dark-plus",
        nameEn = "VS Code Dark+",
        nameVi = "VS Code Dark+",
        subtitleEn = "Classic Visual Studio Code dark",
        subtitleVi = "Tông tối VS Code quen thuộc",
        isDark = true,
        base = 0xFF1E1E1E, mantle = 0xFF252526, crust = 0xFF141414, surface = 0xFF2D2D30,
        overlay = 0xFF525258, hairline = 0xFF3E3E42, text = 0xFFD4D4D4, subtext = 0xFFA0A0A0,
        accent = 0xFF4FC1FF, planAccent = 0xFFC586C0,
        danger = 0xFFF48771, success = 0xFF89D185, warning = 0xFFDCDCAA, caution = 0xFFCE9178,
        keyword = 0xFF569CD6, string = 0xFFCE9178, number = 0xFFB5CEA8, comment = 0xFF6A9955,
        type = 0xFF4EC9B0, diffAdd = 0xFF89D185, diffDel = 0xFFF48771, diffHunk = 0xFFC586C0,
        function = 0xFFDCDCAA, annotation = 0xFFC586C0, operator = 0xFF9CDCFE,
    ),
    buildTheme(
        id = "solarized-dark",
        nameEn = "Solarized Dark",
        nameVi = "Solarized Dark",
        subtitleEn = "Balanced teal dark by Ethan Schoonover",
        subtitleVi = "Nền xanh thẫm Solarized cổ điển",
        isDark = true,
        base = 0xFF002B36, mantle = 0xFF00212B, crust = 0xFF00171F, surface = 0xFF073642,
        overlay = 0xFF586E75, hairline = 0xFF164A57, text = 0xFFD3DFDE, subtext = 0xFF9EB0B0,
        accent = 0xFF268BD2, planAccent = 0xFFEB65A0,
        danger = 0xFFF25C54, success = 0xFF859900, warning = 0xFFB58900, caution = 0xFFCB4B16,
        keyword = 0xFF859900, string = 0xFF2AA198, number = 0xFFD33682, comment = 0xFF657B83,
        type = 0xFFB58900, diffAdd = 0xFF859900, diffDel = 0xFFDC322F, diffHunk = 0xFF6C71C4,
        function = 0xFF268BD2, annotation = 0xFFCB4B16, operator = 0xFF2AA198,
    ),
    buildTheme(
        id = "solarized-osaka-dark",
        nameEn = "Solarized Osaka Dark",
        nameVi = "Solarized Osaka Dark",
        subtitleEn = "Deep oceanic Neovim craft palette",
        subtitleVi = "Tông biển sâu Solarized Osaka",
        isDark = true,
        base = 0xFF00141A, mantle = 0xFF00232C, crust = 0xFF000D11, surface = 0xFF083540,
        overlay = 0xFF4B6770, hairline = 0xFF124654, text = 0xFFDCE7E7, subtext = 0xFF99AEAE,
        accent = 0xFF2AA198, planAccent = 0xFFEC4899,
        danger = 0xFFFF6E67, success = 0xFFA3D977, warning = 0xFFE6C07B, caution = 0xFFFF9E64,
        keyword = 0xFFFF8E52, string = 0xFF2AA198, number = 0xFFE37ED0, comment = 0xFF657B83,
        type = 0xFFE6C07B, diffAdd = 0xFFA3D977, diffDel = 0xFFFF6E67, diffHunk = 0xFF8493FF,
        function = 0xFF47A8F5, annotation = 0xFFF472B6, operator = 0xFF4FD6BE,
    ),
    buildTheme(
        id = "gruvbox-dark",
        nameEn = "Gruvbox Dark",
        nameVi = "Gruvbox Dark",
        subtitleEn = "Warm retro earthy contrast",
        subtitleVi = "Tông ấm hoài cổ Gruvbox",
        isDark = true,
        base = 0xFF282828, mantle = 0xFF1D2021, crust = 0xFF141617, surface = 0xFF3C3836,
        overlay = 0xFF665C54, hairline = 0xFF504945, text = 0xFFEBDBB2, subtext = 0xFFBDAE93,
        accent = 0xFF83A598, planAccent = 0xFFD3869B,
        danger = 0xFFFC5C49, success = 0xFFB8BB26, warning = 0xFFFABD2F, caution = 0xFFFE8019,
        keyword = 0xFFFB4934, string = 0xFFB8BB26, number = 0xFFD3869B, comment = 0xFF928374,
        type = 0xFFFABD2F, diffAdd = 0xFFB8BB26, diffDel = 0xFFFB4934, diffHunk = 0xFFD3869B,
        function = 0xFF8EC07C, annotation = 0xFFFE8019, operator = 0xFF83A598,
    ),
    buildTheme(
        id = "tokyo-night",
        nameEn = "Tokyo Night",
        nameVi = "Tokyo Night",
        subtitleEn = "Clean midnight indigo & neon highlights",
        subtitleVi = "Nền đêm chàm sáng rõ chữ",
        isDark = true,
        base = 0xFF1A1B26, mantle = 0xFF16161E, crust = 0xFF101016, surface = 0xFF24283B,
        overlay = 0xFF565F89, hairline = 0xFF3B4261, text = 0xFFC0CAF5, subtext = 0xFFA9B1D6,
        accent = 0xFF7AA2F7, planAccent = 0xFFF7768E,
        danger = 0xFFF7768E, success = 0xFF9ECE6A, warning = 0xFFE0AF68, caution = 0xFFFF9E64,
        keyword = 0xFFBB9AF7, string = 0xFF9ECE6A, number = 0xFFFF9E64, comment = 0xFF565F89,
        type = 0xFF2AC3DE, diffAdd = 0xFF9ECE6A, diffDel = 0xFFF7768E, diffHunk = 0xFFBB9AF7,
        function = 0xFF7AA2F7, annotation = 0xFFF7768E, operator = 0xFF89DDFF,
    ),
    buildTheme(
        id = "one-dark-pro",
        nameEn = "One Dark Pro",
        nameVi = "One Dark Pro",
        subtitleEn = "Atom One Dark iconic balance",
        subtitleVi = "Tông Atom One Dark kinh điển",
        isDark = true,
        base = 0xFF282C34, mantle = 0xFF21252B, crust = 0xFF181A1F, surface = 0xFF333842,
        overlay = 0xFF5C6370, hairline = 0xFF3E4451, text = 0xFFDCE0E8, subtext = 0xFFABB2BF,
        accent = 0xFF61AFEF, planAccent = 0xFFC678DD,
        danger = 0xFFE5757E, success = 0xFF98C379, warning = 0xFFE5C07B, caution = 0xFFD19A66,
        keyword = 0xFFC678DD, string = 0xFF98C379, number = 0xFFD19A66, comment = 0xFF7F848E,
        type = 0xFFE5C07B, diffAdd = 0xFF98C379, diffDel = 0xFFE06C75, diffHunk = 0xFFC678DD,
        function = 0xFF61AFEF, annotation = 0xFF56B6C2, operator = 0xFF56B6C2,
    ),
    buildTheme(
        id = "dracula",
        nameEn = "Dracula",
        nameVi = "Dracula",
        subtitleEn = "Signature purple, pink & mint",
        subtitleVi = "Sắc tím Dracula rực rỡ",
        isDark = true,
        base = 0xFF282A36, mantle = 0xFF21222C, crust = 0xFF191A21, surface = 0xFF343746,
        overlay = 0xFF6272A4, hairline = 0xFF44475A, text = 0xFFF8F8F2, subtext = 0xFFB8BDDD,
        accent = 0xFFBD93F9, planAccent = 0xFFFF79C6,
        danger = 0xFFFF5555, success = 0xFF50FA7B, warning = 0xFFF1FA8C, caution = 0xFFFFB86C,
        keyword = 0xFFFF79C6, string = 0xFFF1FA8C, number = 0xFFBD93F9, comment = 0xFF6272A4,
        type = 0xFF8BE9FD, diffAdd = 0xFF50FA7B, diffDel = 0xFFFF5555, diffHunk = 0xFFBD93F9,
        function = 0xFF50FA7B, annotation = 0xFFFF79C6, operator = 0xFF8BE9FD,
    ),
    buildTheme(
        id = "nord",
        nameEn = "Nord",
        nameVi = "Nord",
        subtitleEn = "Arctic frost muted blue palette",
        subtitleVi = "Tông băng Bắc Âu dịu mắt",
        isDark = true,
        base = 0xFF2E3440, mantle = 0xFF242933, crust = 0xFF1B1F27, surface = 0xFF3B4252,
        overlay = 0xFF616E88, hairline = 0xFF4C566A, text = 0xFFECEFF4, subtext = 0xFFD8DEE9,
        accent = 0xFF88C0D0, planAccent = 0xFFC09AB9,
        danger = 0xFFE4828A, success = 0xFFA3BE8C, warning = 0xFFEBCB8B, caution = 0xFFD08770,
        keyword = 0xFF81A1C1, string = 0xFFA3BE8C, number = 0xFFB48EAD, comment = 0xFF616E88,
        type = 0xFF8FBCBB, diffAdd = 0xFFA3BE8C, diffDel = 0xFFBF616A, diffHunk = 0xFFB48EAD,
        function = 0xFF88C0D0, annotation = 0xFFD08770, operator = 0xFF81A1C1,
    ),
    buildTheme(
        id = "rose-pine",
        nameEn = "Rosé Pine",
        nameVi = "Rosé Pine",
        subtitleEn = "Soho pine darkness with warm iris & rose",
        subtitleVi = "Nền tối ấm phối tím oải hương",
        isDark = true,
        base = 0xFF191724, mantle = 0xFF1F1D2E, crust = 0xFF12101A, surface = 0xFF26233A,
        overlay = 0xFF6E6A86, hairline = 0xFF403D52, text = 0xFFE0DEF4, subtext = 0xFFB5B0CF,
        accent = 0xFFC4A7E7, planAccent = 0xFFEBBCBA,
        danger = 0xFFEB6F92, success = 0xFF9CCFD8, warning = 0xFFF6C177, caution = 0xFFEA9A97,
        keyword = 0xFF31748F, string = 0xFFF6C177, number = 0xFFC4A7E7, comment = 0xFF6E6A86,
        type = 0xFF9CCFD8, diffAdd = 0xFF9CCFD8, diffDel = 0xFFEB6F92, diffHunk = 0xFFC4A7E7,
        function = 0xFFEBBCBA, annotation = 0xFFEA9A97, operator = 0xFF9CCFD8,
    ),
    buildTheme(
        id = "oled-black",
        nameEn = "OLED Pure Black",
        nameVi = "Đen Thuần OLED",
        subtitleEn = "True #000000 canvas with sharp hairlines",
        subtitleVi = "Nền đen tuyệt đối cho màn AMOLED",
        isDark = true,
        base = 0xFF000000, mantle = 0xFF0C0C10, crust = 0xFF000000, surface = 0xFF17171F,
        overlay = 0xFF5C6275, hairline = 0xFF2A2B36, text = 0xFFF4F6FB, subtext = 0xFFA7B0C4,
        accent = 0xFF89B4FA, planAccent = 0xFFF5C2E7,
        danger = 0xFFF38BA8, success = 0xFFA6E3A1, warning = 0xFFF9E2AF, caution = 0xFFFAB387,
        keyword = 0xFFCBA6F7, string = 0xFFA6E3A1, number = 0xFFFAB387, comment = 0xFF747B8F,
        type = 0xFFF9E2AF, diffAdd = 0xFFA6E3A1, diffDel = 0xFFF38BA8, diffHunk = 0xFFCBA6F7,
        function = 0xFF89B4FA, annotation = 0xFFF5C2E7, operator = 0xFF89DCEB,
    ),
    // --- 7 Light Themes ---
    buildTheme(
        id = "catppuccin-latte",
        nameEn = "Catppuccin Latte",
        nameVi = "Catppuccin Latte",
        subtitleEn = "Warm soft daylight slate",
        subtitleVi = "Nền sáng dịu nhẹ Catppuccin",
        isDark = false,
        base = 0xFFEFF1F5, mantle = 0xFFE6E9EF, crust = 0xFFDCE0E8, surface = 0xFFCCD0DA,
        overlay = 0xFF7C7F93, hairline = 0xFFACB0BE, text = 0xFF1F2335, subtext = 0xFF4C4F69,
        accent = 0xFF1E66F5, planAccent = 0xFFAE1F79,
        danger = 0xFFD20F39, success = 0xFF177E39, warning = 0xFFA96700, caution = 0xFFCF4C10,
        keyword = 0xFF8839EF, string = 0xFF40A02B, number = 0xFFFE640B, comment = 0xFF6C6F85,
        type = 0xFFDF8E1D, diffAdd = 0xFF177E39, diffDel = 0xFFD20F39, diffHunk = 0xFF8839EF,
        function = 0xFF1E66F5, annotation = 0xFFAE1F79, operator = 0xFF04A5E5,
    ),
    buildTheme(
        id = "github-light",
        nameEn = "GitHub Light",
        nameVi = "GitHub Light",
        subtitleEn = "Crisp white paper & GitHub blue",
        subtitleVi = "Nền trắng sáng GitHub sắc nét",
        isDark = false,
        base = 0xFFFFFFFF, mantle = 0xFFF6F8FA, crust = 0xFFEAEEF2, surface = 0xFFE7ECF2,
        overlay = 0xFF6E7781, hairline = 0xFFD0D7DE, text = 0xFF1F2328, subtext = 0xFF57606A,
        accent = 0xFF0969DA, planAccent = 0xFFBF3989,
        danger = 0xFFCF222E, success = 0xFF1A7F37, warning = 0xFF9A6700, caution = 0xFFBC4C00,
        keyword = 0xFFCF222E, string = 0xFF0A3069, number = 0xFF0550AE, comment = 0xFF6E7781,
        type = 0xFF953800, diffAdd = 0xFF1A7F37, diffDel = 0xFFCF222E, diffHunk = 0xFF8250DF,
        function = 0xFF8250DF, annotation = 0xFFBF3989, operator = 0xFF0550AE,
    ),
    buildTheme(
        id = "vscode-light-plus",
        nameEn = "VS Code Light+",
        nameVi = "VS Code Light+",
        subtitleEn = "Visual Studio Code crisp daylight",
        subtitleVi = "Tông sáng VS Code rõ chữ",
        isDark = false,
        base = 0xFFFFFFFF, mantle = 0xFFF3F3F3, crust = 0xFFE5E5E5, surface = 0xFFE2E6ED,
        overlay = 0xFF71717A, hairline = 0xFFD4D4D8, text = 0xFF1B1B1E, subtext = 0xFF52525B,
        accent = 0xFF005FB8, planAccent = 0xFFAF00DB,
        danger = 0xFFC72E0F, success = 0xFF16825D, warning = 0xFF8F6B00, caution = 0xFFB35900,
        keyword = 0xFF0000FF, string = 0xFFA31515, number = 0xFF098658, comment = 0xFF008000,
        type = 0xFF267F99, diffAdd = 0xFF16825D, diffDel = 0xFFC72E0F, diffHunk = 0xFFAF00DB,
        function = 0xFF795E26, annotation = 0xFFAF00DB, operator = 0xFF0451A5,
    ),
    buildTheme(
        id = "solarized-light",
        nameEn = "Solarized Light",
        nameVi = "Solarized Light",
        subtitleEn = "Warm cream paper with crisp slate ink",
        subtitleVi = "Giấy kem ấm Solarized Light",
        isDark = false,
        base = 0xFFFDF6E3, mantle = 0xFFF2EBD7, crust = 0xFFE6DEC6, surface = 0xFFE0D7BD,
        overlay = 0xFF728184, hairline = 0xFFC9C0A6, text = 0xFF1E373E, subtext = 0xFF4F6267,
        accent = 0xFF0B6FB8, planAccent = 0xFFC22D74,
        danger = 0xFFCB2B28, success = 0xFF557D00, warning = 0xFF9C7200, caution = 0xFFC14210,
        keyword = 0xFF6B8400, string = 0xFF147E76, number = 0xFFC22D74, comment = 0xFF657B83,
        type = 0xFF9C7200, diffAdd = 0xFF557D00, diffDel = 0xFFCB2B28, diffHunk = 0xFF595EC2,
        function = 0xFF0B6FB8, annotation = 0xFFC14210, operator = 0xFF147E76,
    ),
    buildTheme(
        id = "solarized-osaka-light",
        nameEn = "Solarized Osaka Light",
        nameVi = "Solarized Osaka Light",
        subtitleEn = "Clean daylight counterpart to Osaka Dark",
        subtitleVi = "Bản nền sáng hài hòa của Osaka",
        isDark = false,
        base = 0xFFFAF4E4, mantle = 0xFFF0E8D2, crust = 0xFFE4DABF, surface = 0xFFDCD1B5,
        overlay = 0xFF6D7B7E, hairline = 0xFFC5B99C, text = 0xFF16333B, subtext = 0xFF495B60,
        accent = 0xFF0F7C73, planAccent = 0xFFBF2470,
        danger = 0xFFC8342F, success = 0xFF2D7E3A, warning = 0xFF9E6B00, caution = 0xFFC24914,
        keyword = 0xFFBF4916, string = 0xFF0F7C73, number = 0xFFC82F7A, comment = 0xFF6A7D82,
        type = 0xFF9A6E00, diffAdd = 0xFF2D7E3A, diffDel = 0xFFC8342F, diffHunk = 0xFF555CCB,
        function = 0xFF0D69AD, annotation = 0xFFC82F7A, operator = 0xFF0F7C73,
    ),
    buildTheme(
        id = "gruvbox-light",
        nameEn = "Gruvbox Light",
        nameVi = "Gruvbox Light",
        subtitleEn = "Warm parchment retro contrasts",
        subtitleVi = "Giấy ngà ấm Gruvbox",
        isDark = false,
        base = 0xFFFBF1C7, mantle = 0xFFF2E5BC, crust = 0xFFE7D7A7, surface = 0xFFDECBA0,
        overlay = 0xFF7C6F64, hairline = 0xFFC6B68E, text = 0xFF282828, subtext = 0xFF504945,
        accent = 0xFF076678, planAccent = 0xFF8F3F71,
        danger = 0xFF9D0006, success = 0xFF687A08, warning = 0xFFA46A09, caution = 0xFFAF3A03,
        keyword = 0xFF9D0006, string = 0xFF687A08, number = 0xFF8F3F71, comment = 0xFF7C6F64,
        type = 0xFFA46A09, diffAdd = 0xFF687A08, diffDel = 0xFF9D0006, diffHunk = 0xFF8F3F71,
        function = 0xFF427B58, annotation = 0xFFAF3A03, operator = 0xFF076678,
    ),
    buildTheme(
        id = "rose-pine-dawn",
        nameEn = "Rosé Pine Dawn",
        nameVi = "Rosé Pine Dawn",
        subtitleEn = "Warm dawn paper with muted pine accents",
        subtitleVi = "Sắc giấy bình minh dịu nhẹ",
        isDark = false,
        base = 0xFFFAF4ED, mantle = 0xFFF2E9DE, crust = 0xFFE8DDD0, surface = 0xFFDFD5E1,
        overlay = 0xFF797593, hairline = 0xFFC6BDD2, text = 0xFF3E3A5A, subtext = 0xFF5C5877,
        accent = 0xFF286983, planAccent = 0xFF9E3654,
        danger = 0xFF9E3654, success = 0xFF286983, warning = 0xFFAA6812, caution = 0xFFBE5855,
        keyword = 0xFF286983, string = 0xFFAA6812, number = 0xFF7E6699, comment = 0xFF797593,
        type = 0xFF56949F, diffAdd = 0xFF286983, diffDel = 0xFF9E3654, diffHunk = 0xFF7E6699,
        function = 0xFFAE5254, annotation = 0xFF7E6699, operator = 0xFF286983,
    ),
)

internal val ACCENT_PRESETS: List<AccentPreset> = listOf(
    AccentPreset("theme", "Theme default", "Theo theme", Color.Unspecified, Color.Unspecified),
    AccentPreset("blue", "Blue", "Xanh dương", Color(0xFF89B4FA), Color(0xFF1E66F5)),
    AccentPreset("cyan", "Cyan", "Xanh ngọc", Color(0xFF38BDF8), Color(0xFF0369A1)),
    AccentPreset("green", "Green", "Xanh lá", Color(0xFF4ADE80), Color(0xFF15803D)),
    AccentPreset("amber", "Amber", "Vàng hổ phách", Color(0xFFFBBF24), Color(0xFFA16207)),
    AccentPreset("orange", "Orange", "Cam", Color(0xFFFB923C), Color(0xFFC2410C)),
    AccentPreset("pink", "Pink", "Hồng", Color(0xFFF472B6), Color(0xFFBE185D)),
    AccentPreset("purple", "Purple", "Tím", Color(0xFFC084FC), Color(0xFF7E22CE)),
    AccentPreset("red", "Red", "Đỏ", Color(0xFFF87171), Color(0xFFB91C1C)),
)

internal enum class ThemePickerFilter { ALL, DARK, LIGHT }

internal enum class ThemeMode(val code: String) {
    SYSTEM("system"),
    DARK("dark"),
    LIGHT("light");

    companion object {
        fun fromCode(raw: String?, fallback: ThemeMode = DARK): ThemeMode =
            entries.firstOrNull { it.code == raw?.trim()?.lowercase() } ?: fallback
    }
}

internal enum class ThemeEditSlot { DARK, LIGHT }

internal fun filterThemes(filter: ThemePickerFilter): List<ModexThemeSpec> = when (filter) {
    ThemePickerFilter.ALL -> MODEX_THEMES
    ThemePickerFilter.DARK -> MODEX_THEMES.filter { it.palette.isDark }
    ThemePickerFilter.LIGHT -> MODEX_THEMES.filterNot { it.palette.isDark }
}

internal fun themeSpecById(themeId: String): ModexThemeSpec {
    val normalized = themeId.trim().lowercase()
    return MODEX_THEMES.firstOrNull { it.id == normalized } ?: MODEX_THEMES.first()
}

internal fun darkThemeSpecById(themeId: String): ModexThemeSpec {
    val normalized = themeId.trim().lowercase()
    return MODEX_THEMES.firstOrNull { it.id == normalized && it.palette.isDark }
        ?: MODEX_THEMES.first { it.palette.isDark }
}

internal fun lightThemeSpecById(themeId: String): ModexThemeSpec {
    val normalized = themeId.trim().lowercase()
    return MODEX_THEMES.firstOrNull { it.id == normalized && !it.palette.isDark }
        ?: MODEX_THEMES.first { !it.palette.isDark }
}

internal fun resolveActiveThemeId(
    mode: ThemeMode,
    darkThemeId: String,
    lightThemeId: String,
    systemIsDark: Boolean,
): String = when (mode) {
    ThemeMode.DARK -> darkThemeSpecById(darkThemeId).id
    ThemeMode.LIGHT -> lightThemeSpecById(lightThemeId).id
    ThemeMode.SYSTEM -> if (systemIsDark) darkThemeSpecById(darkThemeId).id else lightThemeSpecById(lightThemeId).id
}

internal fun accentPresetById(accentId: String): AccentPreset {
    val normalized = accentId.trim().lowercase(Locale.ROOT)
    return ACCENT_PRESETS.firstOrNull { it.id == normalized } ?: ACCENT_PRESETS.first()
}

internal fun normalizeCustomAccentHex(raw: String): String? {
    if (raw.any { it == '\r' || it == '\n' || it == '\u0000' }) return null
    val trimmed = raw.trim()
    if (trimmed.length != 7 || trimmed[0] != '#') return null
    for (i in 1 until trimmed.length) {
        val ch = trimmed[i]
        val isHex = ch in '0'..'9' || ch in 'a'..'f' || ch in 'A'..'F'
        if (!isHex) return null
    }
    return trimmed.uppercase(Locale.ROOT)
}

internal fun normalizeAccentId(raw: String?): String {
    val candidate = raw.orEmpty()
    val presetMatch = ACCENT_PRESETS.firstOrNull { it.id == candidate.trim().lowercase(Locale.ROOT) }
    if (presetMatch != null) return presetMatch.id
    return normalizeCustomAccentHex(candidate) ?: ACCENT_PRESETS.first().id
}

internal fun parseHexColor(hex: String): Color? {
    val canonical = normalizeCustomAccentHex(hex) ?: return null
    val rgb = canonical.substring(1).toLongOrNull(16) ?: return null
    return Color(0xFF000000L or rgb)
}

internal fun colorToHex(color: Color): String {
    val r = (color.red.coerceIn(0f, 1f) * 255f + 0.5f).toInt().coerceIn(0, 255)
    val g = (color.green.coerceIn(0f, 1f) * 255f + 0.5f).toInt().coerceIn(0, 255)
    val b = (color.blue.coerceIn(0f, 1f) * 255f + 0.5f).toInt().coerceIn(0, 255)
    return String.format(Locale.ROOT, "#%02X%02X%02X", r, g, b)
}

internal data class HslColor(
    val hue: Float,
    val saturation: Float,
    val lightness: Float,
)

internal fun colorToHsl(color: Color): HslColor {
    val r = color.red.coerceIn(0f, 1f)
    val g = color.green.coerceIn(0f, 1f)
    val b = color.blue.coerceIn(0f, 1f)
    val maxC = max(r, max(g, b))
    val minC = min(r, min(g, b))
    val delta = maxC - minC
    val l = (maxC + minC) * 0.5f
    if (delta < 1e-4f) return HslColor(0f, 0f, l)
    val s = if (l > 0.5f) delta / (2f - maxC - minC) else delta / (maxC + minC)
    val rawHue = when (maxC) {
        r -> ((g - b) / delta) % 6f
        g -> ((b - r) / delta) + 2f
        else -> ((r - g) / delta) + 4f
    } * 60f
    return HslColor((rawHue + 360f) % 360f, s.coerceIn(0f, 1f), l.coerceIn(0f, 1f))
}

internal fun hslToColor(hue: Float, saturation: Float, lightness: Float): Color {
    val h = ((hue % 360f) + 360f) % 360f
    val s = saturation.coerceIn(0f, 1f)
    val l = lightness.coerceIn(0f, 1f)
    if (s < 1e-4f) return Color(l, l, l, 1f)
    val c = (1f - abs(2f * l - 1f)) * s
    val x = c * (1f - abs((h / 60f) % 2f - 1f))
    val m = l - c * 0.5f
    val (r1, g1, b1) = when {
        h < 60f -> Triple(c, x, 0f)
        h < 120f -> Triple(x, c, 0f)
        h < 180f -> Triple(0f, c, x)
        h < 240f -> Triple(0f, x, c)
        h < 300f -> Triple(x, 0f, c)
        else -> Triple(c, 0f, x)
    }
    return Color(
        red = (r1 + m).coerceIn(0f, 1f),
        green = (g1 + m).coerceIn(0f, 1f),
        blue = (b1 + m).coerceIn(0f, 1f),
        alpha = 1f,
    )
}

/**
 * Derives a lush 3-color aurora harmony for any accent:
 * - first: analogous shift (+38°)
 * - second: opposite analogous shift (-42°)
 * - third: gentle triadic companion (+122°)
 */
internal fun deriveAccentHarmony(accent: Color, isDark: Boolean): Triple<Color, Color, Color> {
    val hsl = colorToHsl(accent)
    if (hsl.saturation < 0.08f) {
        val anchorHue = 218f
        val sat = if (isDark) 0.22f else 0.18f
        val light = if (isDark) 0.60f else 0.52f
        return Triple(
            hslToColor(anchorHue + 38f, sat, light),
            hslToColor(anchorHue - 42f, (sat * 0.90f).coerceIn(0.10f, 0.30f), (light + 0.03f).coerceIn(0.40f, 0.72f)),
            hslToColor(anchorHue + 122f, (sat * 0.78f).coerceIn(0.10f, 0.26f), (light - 0.02f).coerceIn(0.38f, 0.68f)),
        )
    }
    val satA = (hsl.saturation * 1.05f).coerceIn(0.45f, if (isDark) 0.88f else 0.78f)
    val satB = (hsl.saturation * 0.96f).coerceIn(0.42f, if (isDark) 0.85f else 0.75f)
    val satT = (hsl.saturation * 0.80f).coerceIn(0.34f, if (isDark) 0.76f else 0.66f)
    val lightA = if (isDark) hsl.lightness.coerceIn(0.48f, 0.70f) else hsl.lightness.coerceIn(0.38f, 0.56f)
    val lightB = if (isDark) (hsl.lightness + 0.04f).coerceIn(0.50f, 0.72f) else (hsl.lightness + 0.02f).coerceIn(0.40f, 0.58f)
    val lightT = if (isDark) hsl.lightness.coerceIn(0.46f, 0.66f) else hsl.lightness.coerceIn(0.40f, 0.58f)
    return Triple(
        hslToColor(hsl.hue + 38f, satA, lightA),
        hslToColor(hsl.hue - 42f, satB, lightB),
        hslToColor(hsl.hue + 122f, satT, lightT),
    )
}

private fun colorRgbDistance(a: Color, b: Color): Float =
    abs(a.red - b.red) + abs(a.green - b.green) + abs(a.blue - b.blue)

internal fun colorHueDegrees(color: Color): Float {
    val maxC = max(color.red, max(color.green, color.blue))
    val minC = min(color.red, min(color.green, color.blue))
    val delta = maxC - minC
    if (delta < 1e-4f) return 0f
    val raw = when (maxC) {
        color.red -> ((color.green - color.blue) / delta) % 6f
        color.green -> ((color.blue - color.red) / delta) + 2f
        else -> ((color.red - color.green) / delta) + 4f
    } * 60f
    return (raw + 360f) % 360f
}

internal fun hueDeltaDegrees(a: Color, b: Color): Float {
    val diff = abs(colorHueDegrees(a) - colorHueDegrees(b))
    return if (diff > 180f) 360f - diff else diff
}

internal fun resolveThemeAndSyntax(
    themeId: String,
    accentId: String = "theme",
): Pair<ModexPalette, SyntaxPalette> {
    val spec = themeSpecById(themeId)
    val basePalette = spec.palette
    val normalizedPreset = ACCENT_PRESETS.firstOrNull { it.id == accentId.trim().lowercase(Locale.ROOT) }
    val customHex = if (normalizedPreset == null) normalizeCustomAccentHex(accentId) else null
    val customColor = customHex?.let(::parseHexColor)
    val resolvedAccentId = normalizedPreset?.id ?: customHex ?: ACCENT_PRESETS.first().id
    val effectiveAccent = when {
        normalizedPreset != null && normalizedPreset.id == "theme" -> basePalette.accent
        normalizedPreset != null && basePalette.isDark -> normalizedPreset.darkColor
        normalizedPreset != null -> normalizedPreset.lightColor
        customColor != null -> customColor
        else -> basePalette.accent
    }

    val safePlanAccent = run {
        val accentHue = colorHueDegrees(effectiveAccent)
        val accentInPinkOrRose = resolvedAccentId == "pink" || accentHue >= 275f || accentHue <= 20f
        val basePlanHue = colorHueDegrees(basePalette.planAccent)
        val basePlanInPinkOrRose = basePlanHue >= 275f || basePlanHue <= 20f
        val keepDefault = resolvedAccentId != "pink" &&
            hueDeltaDegrees(basePalette.planAccent, effectiveAccent) >= 55f &&
            colorRgbDistance(basePalette.planAccent, effectiveAccent) >= 0.45f &&
            !(accentInPinkOrRose && basePlanInPinkOrRose)
        if (keepDefault) {
            basePalette.planAccent
        } else {
            val candidates = if (accentInPinkOrRose) {
                if (basePalette.isDark) {
                    listOf(Color(0xFF7AA2F7), Color(0xFF38BDF8), Color(0xFF60A5FA))
                } else {
                    listOf(Color(0xFF1D4ED8), Color(0xFF0369A1), Color(0xFF0E7490))
                }
            } else {
                val fallbacks = if (basePalette.isDark) {
                    listOf(Color(0xFFF5C2E7), Color(0xFF7AA2F7), Color(0xFF38BDF8), Color(0xFF4ADE80))
                } else {
                    listOf(Color(0xFFBE185D), Color(0xFF1D4ED8), Color(0xFF0369A1), Color(0xFF0F766E))
                }
                listOf(basePalette.planAccent) + fallbacks
            }
            candidates.firstOrNull {
                hueDeltaDegrees(it, effectiveAccent) >= 55f && colorRgbDistance(it, effectiveAccent) >= 0.45f
            } ?: candidates.maxBy { hueDeltaDegrees(it, effectiveAccent) }
        }
    }

    val resolvedPalette = basePalette.copy(
        accent = effectiveAccent,
        onAccent = contrastInkFor(effectiveAccent),
        planAccent = safePlanAccent,
    )
    return resolvedPalette to spec.syntax
}
