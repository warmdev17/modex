// Package theme provides Modex's curated 19 Dark/Light developer palettes,
// 9 accent presets, and Plan-mode collision resolution aligned 1:1 with Android
// ThemeCatalog.kt and Desktop desktop/src/theme/catalog.ts.
package theme

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// Palette captures semantic UI surface, ink, and status hex colors.
type Palette struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	IsDark     bool   `json:"is_dark"`
	Base       string `json:"base"`
	Mantle     string `json:"mantle"`
	Crust      string `json:"crust"`
	Surface    string `json:"surface"`
	Overlay    string `json:"overlay"`
	Hairline   string `json:"hairline"`
	Text       string `json:"text"`
	Subtext    string `json:"subtext"`
	Accent     string `json:"accent"`
	PlanAccent string `json:"plan_accent"`
	Danger     string `json:"danger"`
	Success    string `json:"success"`
	Warning    string `json:"warning"`
	Caution    string `json:"caution"`
	OnAccent   string `json:"on_accent"`
	OnPlan     string `json:"on_plan"`
}

// SyntaxPalette captures syntax highlighting and diff hex colors.
type SyntaxPalette struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Keyword    string `json:"keyword"`
	String     string `json:"string"`
	Number     string `json:"number"`
	Comment    string `json:"comment"`
	Type       string `json:"type"`
	DiffAdd    string `json:"diff_add"`
	DiffDel    string `json:"diff_del"`
	DiffHunk   string `json:"diff_hunk"`
	Function   string `json:"function"`
	Annotation string `json:"annotation"`
	Operator   string `json:"operator"`
}

// Spec pairs bilingual display names with UI and syntax palettes.
type Spec struct {
	ID         string        `json:"id"`
	NameEn     string        `json:"name_en"`
	NameVi     string        `json:"name_vi"`
	SubtitleEn string        `json:"subtitle_en"`
	SubtitleVi string        `json:"subtitle_vi"`
	Palette    Palette       `json:"palette"`
	Syntax     SyntaxPalette `json:"syntax"`
}

// AccentPreset defines a curated dual-mode accent override.
type AccentPreset struct {
	ID         string `json:"id"`
	NameEn     string `json:"name_en"`
	NameVi     string `json:"name_vi"`
	DarkColor  string `json:"dark_color"`
	LightColor string `json:"light_color"`
}

// ResolvedTheme holds the effective theme, accent-adjusted palette, and syntax tokens.
type ResolvedTheme struct {
	Spec     Spec
	Palette  Palette
	Syntax   SyntaxPalette
	AccentID string
}

type themeDef struct {
	id         string
	nameEn     string
	nameVi     string
	subtitleEn string
	subtitleVi string
	isDark     bool
	base       string
	mantle     string
	crust      string
	surface    string
	overlay    string
	hairline   string
	text       string
	subtext    string
	accent     string
	planAccent string
	danger     string
	success    string
	warning    string
	caution    string
	keyword    string
	str        string
	number     string
	comment    string
	typ        string
	diffAdd    string
	diffDel    string
	diffHunk   string
	function   string
	annotation string
	operator   string
}

func buildSpec(d themeDef) Spec {
	return Spec{
		ID:         d.id,
		NameEn:     d.nameEn,
		NameVi:     d.nameVi,
		SubtitleEn: d.subtitleEn,
		SubtitleVi: d.subtitleVi,
		Palette: Palette{
			ID:         d.id,
			Name:       d.nameEn,
			IsDark:     d.isDark,
			Base:       d.base,
			Mantle:     d.mantle,
			Crust:      d.crust,
			Surface:    d.surface,
			Overlay:    d.overlay,
			Hairline:   d.hairline,
			Text:       d.text,
			Subtext:    d.subtext,
			Accent:     d.accent,
			PlanAccent: d.planAccent,
			Danger:     d.danger,
			Success:    d.success,
			Warning:    d.warning,
			Caution:    d.caution,
			OnAccent:   ContrastInkFor(d.accent),
			OnPlan:     ContrastInkFor(d.planAccent),
		},
		Syntax: SyntaxPalette{
			ID:         d.id,
			Name:       d.nameEn,
			Keyword:    d.keyword,
			String:     d.str,
			Number:     d.number,
			Comment:    d.comment,
			Type:       d.typ,
			DiffAdd:    d.diffAdd,
			DiffDel:    d.diffDel,
			DiffHunk:   d.diffHunk,
			Function:   d.function,
			Annotation: d.annotation,
			Operator:   d.operator,
		},
	}
}

var catalogSpecs = []Spec{
	// --- 12 Dark Themes ---
	buildSpec(themeDef{
		id: "catppuccin-mocha", nameEn: "Catppuccin Mocha", nameVi: "Catppuccin Mocha",
		subtitleEn: "Default soothing dark slate", subtitleVi: "Nền tối dịu mắt mặc định", isDark: true,
		base: "#1E1E2E", mantle: "#181825", crust: "#11111B", surface: "#313244",
		overlay: "#585B70", hairline: "#45475A", text: "#CDD6F4", subtext: "#BAC2DE",
		accent: "#89B4FA", planAccent: "#F5C2E7", danger: "#F38BA8", success: "#A6E3A1", warning: "#F9E2AF", caution: "#FAB387",
		keyword: "#CBA6F7", str: "#A6E3A1", number: "#FAB387", comment: "#6C7086", typ: "#F9E2AF",
		diffAdd: "#A6E3A1", diffDel: "#F38BA8", diffHunk: "#CBA6F7", function: "#89B4FA", annotation: "#F5C2E7", operator: "#89DCEB",
	}),
	buildSpec(themeDef{
		id: "github-dark", nameEn: "GitHub Dark", nameVi: "GitHub Dark",
		subtitleEn: "GitHub dark canvas & crisp blue", subtitleVi: "Nền tối GitHub sắc xanh rõ nét", isDark: true,
		base: "#0D1117", mantle: "#161B22", crust: "#090C10", surface: "#21262D",
		overlay: "#484F58", hairline: "#30363D", text: "#F0F6FC", subtext: "#9198A1",
		accent: "#58A6FF", planAccent: "#F778BA", danger: "#FF7B72", success: "#56D364", warning: "#E3B341", caution: "#FFA657",
		keyword: "#FF7B72", str: "#A5D6FF", number: "#79C0FF", comment: "#8B949E", typ: "#FFA657",
		diffAdd: "#56D364", diffDel: "#FF7B72", diffHunk: "#D2A8FF", function: "#D2A8FF", annotation: "#F778BA", operator: "#79C0FF",
	}),
	buildSpec(themeDef{
		id: "vscode-dark-plus", nameEn: "VS Code Dark+", nameVi: "VS Code Dark+",
		subtitleEn: "Classic Visual Studio Code dark", subtitleVi: "Tông tối VS Code quen thuộc", isDark: true,
		base: "#1E1E1E", mantle: "#252526", crust: "#141414", surface: "#2D2D30",
		overlay: "#525258", hairline: "#3E3E42", text: "#D4D4D4", subtext: "#A0A0A0",
		accent: "#4FC1FF", planAccent: "#C586C0", danger: "#F48771", success: "#89D185", warning: "#DCDCAA", caution: "#CE9178",
		keyword: "#569CD6", str: "#CE9178", number: "#B5CEA8", comment: "#6A9955", typ: "#4EC9B0",
		diffAdd: "#89D185", diffDel: "#F48771", diffHunk: "#C586C0", function: "#DCDCAA", annotation: "#C586C0", operator: "#9CDCFE",
	}),
	buildSpec(themeDef{
		id: "solarized-dark", nameEn: "Solarized Dark", nameVi: "Solarized Dark",
		subtitleEn: "Balanced teal dark by Ethan Schoonover", subtitleVi: "Nền xanh thẫm Solarized cổ điển", isDark: true,
		base: "#002B36", mantle: "#00212B", crust: "#00171F", surface: "#073642",
		overlay: "#586E75", hairline: "#164A57", text: "#D3DFDE", subtext: "#9EB0B0",
		accent: "#268BD2", planAccent: "#EB65A0", danger: "#F25C54", success: "#859900", warning: "#B58900", caution: "#CB4B16",
		keyword: "#859900", str: "#2AA198", number: "#D33682", comment: "#657B83", typ: "#B58900",
		diffAdd: "#859900", diffDel: "#DC322F", diffHunk: "#6C71C4", function: "#268BD2", annotation: "#CB4B16", operator: "#2AA198",
	}),
	buildSpec(themeDef{
		id: "solarized-osaka-dark", nameEn: "Solarized Osaka Dark", nameVi: "Solarized Osaka Dark",
		subtitleEn: "Deep oceanic Neovim craft palette", subtitleVi: "Tông biển sâu Solarized Osaka", isDark: true,
		base: "#00141A", mantle: "#00232C", crust: "#000D11", surface: "#083540",
		overlay: "#4B6770", hairline: "#124654", text: "#DCE7E7", subtext: "#99AEAE",
		accent: "#2AA198", planAccent: "#EC4899", danger: "#FF6E67", success: "#A3D977", warning: "#E6C07B", caution: "#FF9E64",
		keyword: "#FF8E52", str: "#2AA198", number: "#E37ED0", comment: "#657B83", typ: "#E6C07B",
		diffAdd: "#A3D977", diffDel: "#FF6E67", diffHunk: "#8493FF", function: "#47A8F5", annotation: "#F472B6", operator: "#4FD6BE",
	}),
	buildSpec(themeDef{
		id: "gruvbox-dark", nameEn: "Gruvbox Dark", nameVi: "Gruvbox Dark",
		subtitleEn: "Warm retro earthy contrast", subtitleVi: "Tông ấm hoài cổ Gruvbox", isDark: true,
		base: "#282828", mantle: "#1D2021", crust: "#141617", surface: "#3C3836",
		overlay: "#665C54", hairline: "#504945", text: "#EBDBB2", subtext: "#BDAE93",
		accent: "#83A598", planAccent: "#D3869B", danger: "#FC5C49", success: "#B8BB26", warning: "#FABD2F", caution: "#FE8019",
		keyword: "#FB4934", str: "#B8BB26", number: "#D3869B", comment: "#928374", typ: "#FABD2F",
		diffAdd: "#B8BB26", diffDel: "#FB4934", diffHunk: "#D3869B", function: "#8EC07C", annotation: "#FE8019", operator: "#83A598",
	}),
	buildSpec(themeDef{
		id: "tokyo-night", nameEn: "Tokyo Night", nameVi: "Tokyo Night",
		subtitleEn: "Clean midnight indigo & neon highlights", subtitleVi: "Nền đêm chàm sáng rõ chữ", isDark: true,
		base: "#1A1B26", mantle: "#16161E", crust: "#101016", surface: "#24283B",
		overlay: "#565F89", hairline: "#3B4261", text: "#C0CAF5", subtext: "#A9B1D6",
		accent: "#7AA2F7", planAccent: "#F7768E", danger: "#F7768E", success: "#9ECE6A", warning: "#E0AF68", caution: "#FF9E64",
		keyword: "#BB9AF7", str: "#9ECE6A", number: "#FF9E64", comment: "#565F89", typ: "#2AC3DE",
		diffAdd: "#9ECE6A", diffDel: "#F7768E", diffHunk: "#BB9AF7", function: "#7AA2F7", annotation: "#F7768E", operator: "#89DDFF",
	}),
	buildSpec(themeDef{
		id: "one-dark-pro", nameEn: "One Dark Pro", nameVi: "One Dark Pro",
		subtitleEn: "Atom One Dark iconic balance", subtitleVi: "Tông Atom One Dark kinh điển", isDark: true,
		base: "#282C34", mantle: "#21252B", crust: "#181A1F", surface: "#333842",
		overlay: "#5C6370", hairline: "#3E4451", text: "#DCE0E8", subtext: "#ABB2BF",
		accent: "#61AFEF", planAccent: "#C678DD", danger: "#E5757E", success: "#98C379", warning: "#E5C07B", caution: "#D19A66",
		keyword: "#C678DD", str: "#98C379", number: "#D19A66", comment: "#7F848E", typ: "#E5C07B",
		diffAdd: "#98C379", diffDel: "#E06C75", diffHunk: "#C678DD", function: "#61AFEF", annotation: "#56B6C2", operator: "#56B6C2",
	}),
	buildSpec(themeDef{
		id: "dracula", nameEn: "Dracula", nameVi: "Dracula",
		subtitleEn: "Signature purple, pink & mint", subtitleVi: "Sắc tím Dracula rực rỡ", isDark: true,
		base: "#282A36", mantle: "#21222C", crust: "#191A21", surface: "#343746",
		overlay: "#6272A4", hairline: "#44475A", text: "#F8F8F2", subtext: "#B8BDDD",
		accent: "#BD93F9", planAccent: "#FF79C6", danger: "#FF5555", success: "#50FA7B", warning: "#F1FA8C", caution: "#FFB86C",
		keyword: "#FF79C6", str: "#F1FA8C", number: "#BD93F9", comment: "#6272A4", typ: "#8BE9FD",
		diffAdd: "#50FA7B", diffDel: "#FF5555", diffHunk: "#BD93F9", function: "#50FA7B", annotation: "#FF79C6", operator: "#8BE9FD",
	}),
	buildSpec(themeDef{
		id: "nord", nameEn: "Nord", nameVi: "Nord",
		subtitleEn: "Arctic frost muted blue palette", subtitleVi: "Tông băng Bắc Âu dịu mắt", isDark: true,
		base: "#2E3440", mantle: "#242933", crust: "#1B1F27", surface: "#3B4252",
		overlay: "#616E88", hairline: "#4C566A", text: "#ECEFF4", subtext: "#D8DEE9",
		accent: "#88C0D0", planAccent: "#C09AB9", danger: "#E4828A", success: "#A3BE8C", warning: "#EBCB8B", caution: "#D08770",
		keyword: "#81A1C1", str: "#A3BE8C", number: "#B48EAD", comment: "#616E88", typ: "#8FBCBB",
		diffAdd: "#A3BE8C", diffDel: "#BF616A", diffHunk: "#B48EAD", function: "#88C0D0", annotation: "#D08770", operator: "#81A1C1",
	}),
	buildSpec(themeDef{
		id: "rose-pine", nameEn: "Rosé Pine", nameVi: "Rosé Pine",
		subtitleEn: "Soho pine darkness with warm iris & rose", subtitleVi: "Nền tối ấm phối tím oải hương", isDark: true,
		base: "#191724", mantle: "#1F1D2E", crust: "#12101A", surface: "#26233A",
		overlay: "#6E6A86", hairline: "#403D52", text: "#E0DEF4", subtext: "#B5B0CF",
		accent: "#C4A7E7", planAccent: "#EBBCBA", danger: "#EB6F92", success: "#9CCFD8", warning: "#F6C177", caution: "#EA9A97",
		keyword: "#31748F", str: "#F6C177", number: "#C4A7E7", comment: "#6E6A86", typ: "#9CCFD8",
		diffAdd: "#9CCFD8", diffDel: "#EB6F92", diffHunk: "#C4A7E7", function: "#EBBCBA", annotation: "#EA9A97", operator: "#9CCFD8",
	}),
	buildSpec(themeDef{
		id: "oled-black", nameEn: "OLED Pure Black", nameVi: "Đen Thuần OLED",
		subtitleEn: "True #000000 canvas with sharp hairlines", subtitleVi: "Nền đen tuyệt đối cho màn AMOLED", isDark: true,
		base: "#000000", mantle: "#0C0C10", crust: "#000000", surface: "#17171F",
		overlay: "#5C6275", hairline: "#2A2B36", text: "#F4F6FB", subtext: "#A7B0C4",
		accent: "#89B4FA", planAccent: "#F5C2E7", danger: "#F38BA8", success: "#A6E3A1", warning: "#F9E2AF", caution: "#FAB387",
		keyword: "#CBA6F7", str: "#A6E3A1", number: "#FAB387", comment: "#747B8F", typ: "#F9E2AF",
		diffAdd: "#A6E3A1", diffDel: "#F38BA8", diffHunk: "#CBA6F7", function: "#89B4FA", annotation: "#F5C2E7", operator: "#89DCEB",
	}),

	// --- 7 Light Themes ---
	buildSpec(themeDef{
		id: "catppuccin-latte", nameEn: "Catppuccin Latte", nameVi: "Catppuccin Latte",
		subtitleEn: "Warm soft daylight slate", subtitleVi: "Nền sáng dịu nhẹ Catppuccin", isDark: false,
		base: "#EFF1F5", mantle: "#E6E9EF", crust: "#DCE0E8", surface: "#CCD0DA",
		overlay: "#7C7F93", hairline: "#ACB0BE", text: "#1F2335", subtext: "#4C4F69",
		accent: "#1E66F5", planAccent: "#AE1F79", danger: "#D20F39", success: "#177E39", warning: "#A96700", caution: "#CF4C10",
		keyword: "#8839EF", str: "#40A02B", number: "#FE640B", comment: "#6C6F85", typ: "#DF8E1D",
		diffAdd: "#177E39", diffDel: "#D20F39", diffHunk: "#8839EF", function: "#1E66F5", annotation: "#AE1F79", operator: "#04A5E5",
	}),
	buildSpec(themeDef{
		id: "github-light", nameEn: "GitHub Light", nameVi: "GitHub Light",
		subtitleEn: "Crisp white paper & GitHub blue", subtitleVi: "Nền trắng sáng GitHub sắc nét", isDark: false,
		base: "#FFFFFF", mantle: "#F6F8FA", crust: "#EAEEF2", surface: "#E7ECF2",
		overlay: "#6E7781", hairline: "#D0D7DE", text: "#1F2328", subtext: "#57606A",
		accent: "#0969DA", planAccent: "#BF3989", danger: "#CF222E", success: "#1A7F37", warning: "#9A6700", caution: "#BC4C00",
		keyword: "#CF222E", str: "#0A3069", number: "#0550AE", comment: "#6E7781", typ: "#953800",
		diffAdd: "#1A7F37", diffDel: "#CF222E", diffHunk: "#8250DF", function: "#8250DF", annotation: "#BF3989", operator: "#0550AE",
	}),
	buildSpec(themeDef{
		id: "vscode-light-plus", nameEn: "VS Code Light+", nameVi: "VS Code Light+",
		subtitleEn: "Visual Studio Code crisp daylight", subtitleVi: "Tông sáng VS Code rõ chữ", isDark: false,
		base: "#FFFFFF", mantle: "#F3F3F3", crust: "#E5E5E5", surface: "#E2E6ED",
		overlay: "#71717A", hairline: "#D4D4D8", text: "#1B1B1E", subtext: "#52525B",
		accent: "#005FB8", planAccent: "#AF00DB", danger: "#C72E0F", success: "#16825D", warning: "#8F6B00", caution: "#B35900",
		keyword: "#0000FF", str: "#A31515", number: "#098658", comment: "#008000", typ: "#267F99",
		diffAdd: "#16825D", diffDel: "#C72E0F", diffHunk: "#AF00DB", function: "#795E26", annotation: "#AF00DB", operator: "#0451A5",
	}),
	buildSpec(themeDef{
		id: "solarized-light", nameEn: "Solarized Light", nameVi: "Solarized Light",
		subtitleEn: "Warm cream paper with crisp slate ink", subtitleVi: "Giấy kem ấm Solarized Light", isDark: false,
		base: "#FDF6E3", mantle: "#F2EBD7", crust: "#E6DEC6", surface: "#E0D7BD",
		overlay: "#728184", hairline: "#C9C0A6", text: "#1E373E", subtext: "#4F6267",
		accent: "#0B6FB8", planAccent: "#C22D74", danger: "#CB2B28", success: "#557D00", warning: "#9C7200", caution: "#C14210",
		keyword: "#6B8400", str: "#147E76", number: "#C22D74", comment: "#657B83", typ: "#9C7200",
		diffAdd: "#557D00", diffDel: "#CB2B28", diffHunk: "#595EC2", function: "#0B6FB8", annotation: "#C14210", operator: "#147E76",
	}),
	buildSpec(themeDef{
		id: "solarized-osaka-light", nameEn: "Solarized Osaka Light", nameVi: "Solarized Osaka Light",
		subtitleEn: "Clean daylight counterpart to Osaka Dark", subtitleVi: "Bản nền sáng hài hòa của Osaka", isDark: false,
		base: "#FAF4E4", mantle: "#F0E8D2", crust: "#E4DABF", surface: "#DCD1B5",
		overlay: "#6D7B7E", hairline: "#C5B99C", text: "#16333B", subtext: "#495B60",
		accent: "#0F7C73", planAccent: "#BF2470", danger: "#C8342F", success: "#2D7E3A", warning: "#9E6B00", caution: "#C24914",
		keyword: "#BF4916", str: "#0F7C73", number: "#C82F7A", comment: "#6A7D82", typ: "#9A6E00",
		diffAdd: "#2D7E3A", diffDel: "#C8342F", diffHunk: "#555CCB", function: "#0D69AD", annotation: "#C82F7A", operator: "#0F7C73",
	}),
	buildSpec(themeDef{
		id: "gruvbox-light", nameEn: "Gruvbox Light", nameVi: "Gruvbox Light",
		subtitleEn: "Warm parchment retro contrasts", subtitleVi: "Giấy ngà ấm Gruvbox", isDark: false,
		base: "#FBF1C7", mantle: "#F2E5BC", crust: "#E7D7A7", surface: "#DECBA0",
		overlay: "#7C6F64", hairline: "#C6B68E", text: "#282828", subtext: "#504945",
		accent: "#076678", planAccent: "#8F3F71", danger: "#9D0006", success: "#687A08", warning: "#A46A09", caution: "#AF3A03",
		keyword: "#9D0006", str: "#687A08", number: "#8F3F71", comment: "#7C6F64", typ: "#A46A09",
		diffAdd: "#687A08", diffDel: "#9D0006", diffHunk: "#8F3F71", function: "#427B58", annotation: "#AF3A03", operator: "#076678",
	}),
	buildSpec(themeDef{
		id: "rose-pine-dawn", nameEn: "Rosé Pine Dawn", nameVi: "Rosé Pine Dawn",
		subtitleEn: "Warm dawn paper with muted pine accents", subtitleVi: "Sắc giấy bình minh dịu nhẹ", isDark: false,
		base: "#FAF4ED", mantle: "#F2E9DE", crust: "#E8DDD0", surface: "#DFD5E1",
		overlay: "#797593", hairline: "#C6BDD2", text: "#3E3A5A", subtext: "#5C5877",
		accent: "#286983", planAccent: "#9E3654", danger: "#9E3654", success: "#286983", warning: "#AA6812", caution: "#BE5855",
		keyword: "#286983", str: "#AA6812", number: "#7E6699", comment: "#797593", typ: "#56949F",
		diffAdd: "#286983", diffDel: "#9E3654", diffHunk: "#7E6699", function: "#AE5254", annotation: "#7E6699", operator: "#286983",
	}),
}

var accentPresets = []AccentPreset{
	{ID: "theme", NameEn: "Theme default", NameVi: "Theo theme", DarkColor: "", LightColor: ""},
	{ID: "blue", NameEn: "Blue", NameVi: "Xanh dương", DarkColor: "#89B4FA", LightColor: "#1E66F5"},
	{ID: "cyan", NameEn: "Cyan", NameVi: "Xanh ngọc", DarkColor: "#38BDF8", LightColor: "#0369A1"},
	{ID: "green", NameEn: "Green", NameVi: "Xanh lá", DarkColor: "#4ADE80", LightColor: "#15803D"},
	{ID: "amber", NameEn: "Amber", NameVi: "Vàng hổ phách", DarkColor: "#FBBF24", LightColor: "#A16207"},
	{ID: "orange", NameEn: "Orange", NameVi: "Cam", DarkColor: "#FB923C", LightColor: "#C2410C"},
	{ID: "pink", NameEn: "Pink", NameVi: "Hồng", DarkColor: "#F472B6", LightColor: "#BE185D"},
	{ID: "purple", NameEn: "Purple", NameVi: "Tím", DarkColor: "#C084FC", LightColor: "#7E22CE"},
	{ID: "red", NameEn: "Red", NameVi: "Đỏ", DarkColor: "#F87171", LightColor: "#B91C1C"},
}

// All returns a copy of all 19 curated Modex themes.
func All() []Spec { return slices.Clone(catalogSpecs) }

// DarkThemes returns all 12 curated dark themes.
func DarkThemes() []Spec {
	out := make([]Spec, 0, 12)
	for _, spec := range catalogSpecs {
		if spec.Palette.IsDark {
			out = append(out, spec)
		}
	}
	return out
}

// LightThemes returns all 7 curated light themes.
func LightThemes() []Spec {
	out := make([]Spec, 0, 7)
	for _, spec := range catalogSpecs {
		if !spec.Palette.IsDark {
			out = append(out, spec)
		}
	}
	return out
}

// Accents returns a copy of all 9 curated accent presets.
func Accents() []AccentPreset { return slices.Clone(accentPresets) }

// ByID looks up a theme by canonical ID (case-insensitive).
func ByID(id string) (Spec, bool) {
	norm := strings.ToLower(strings.TrimSpace(id))
	for _, spec := range catalogSpecs {
		if spec.ID == norm {
			return spec, true
		}
	}
	return Spec{}, false
}

// AccentByID looks up an accent preset by ID (case-insensitive).
func AccentByID(id string) (AccentPreset, bool) {
	norm := strings.ToLower(strings.TrimSpace(id))
	for _, preset := range accentPresets {
		if preset.ID == norm {
			return preset, true
		}
	}
	return AccentPreset{}, false
}

// NormalizeCustomAccentHex trims whitespace, accepts #RRGGBB (case-insensitive,
// exactly 6 ASCII hex digits after '#'), and returns canonical uppercase #RRGGBB.
// Newlines, control characters, shorthand, alpha channels, and non-hex input are rejected.
func NormalizeCustomAccentHex(raw string) (string, bool) {
	if strings.ContainsAny(raw, "\r\n\x00") {
		return "", false
	}
	s := strings.TrimSpace(raw)
	if len(s) != 7 || s[0] != '#' {
		return "", false
	}
	for i := 1; i < len(s); i++ {
		b := s[i]
		isHex := (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
		if !isHex {
			return "", false
		}
	}
	return strings.ToUpper(s), true
}

func parseHexRGB(hex string) (float64, float64, float64, bool) {
	clean := strings.TrimPrefix(strings.TrimSpace(hex), "#")
	if len(clean) != 6 {
		return 0, 0, 0, false
	}
	n, err := strconv.ParseUint(clean, 16, 32)
	if err != nil {
		return 0, 0, 0, false
	}
	return float64((n >> 16) & 255), float64((n >> 8) & 255), float64(n & 255), true
}

func relativeLuminance(hex string) float64 {
	r, g, b, ok := parseHexRGB(hex)
	if !ok {
		return 0
	}
	lin := func(v float64) float64 {
		s := v / 255.0
		if s <= 0.03928 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(r) + 0.7152*lin(g) + 0.0722*lin(b)
}

func contrastRatio(hexA, hexB string) float64 {
	la := relativeLuminance(hexA)
	lb := relativeLuminance(hexB)
	hi := max(la, lb)
	lo := min(la, lb)
	return (hi + 0.05) / (lo + 0.05)
}

// ContrastInkFor selects high-contrast ink (#11111B vs #FFFFFF) against a solid accent background.
func ContrastInkFor(background string) string {
	const darkInk = "#11111B"
	const lightInk = "#FFFFFF"
	if contrastRatio(background, darkInk) >= contrastRatio(background, lightInk) {
		return darkInk
	}
	return lightInk
}

func colorRGBDistance(a, b string) float64 {
	r1, g1, b1, ok1 := parseHexRGB(a)
	r2, g2, b2, ok2 := parseHexRGB(b)
	if !ok1 || !ok2 {
		return 0
	}
	return (math.Abs(r1-r2) + math.Abs(g1-g2) + math.Abs(b1-b2)) / 255.0
}

func colorHueDegrees(hex string) float64 {
	r, g, b, ok := parseHexRGB(hex)
	if !ok {
		return 0
	}
	r /= 255.0
	g /= 255.0
	b /= 255.0
	maxC := max(r, max(g, b))
	minC := min(r, min(g, b))
	delta := maxC - minC
	if delta < 1e-4 {
		return 0
	}
	var raw float64
	switch maxC {
	case r:
		raw = math.Mod((g-b)/delta, 6)
	case g:
		raw = (b-r)/delta + 2
	default:
		raw = (r-g)/delta + 4
	}
	return math.Mod(raw*60.0+360.0, 360.0)
}

// HueDeltaDegrees returns the shortest angular distance in degrees between two hex hues.
func HueDeltaDegrees(a, b string) float64 {
	diff := math.Abs(colorHueDegrees(a) - colorHueDegrees(b))
	if diff > 180 {
		return 360 - diff
	}
	return diff
}

// Resolve selects the active dark or light theme per mode ("system"|"dark"|"light"),
// applies accent override, and resolves Plan-mode collision avoidance identically to Android/Desktop.
func Resolve(mode, darkThemeID, lightThemeID, accentID string, systemDark bool) ResolvedTheme {
	darkSpec := catalogSpecs[0]
	if s, ok := ByID(darkThemeID); ok && s.Palette.IsDark {
		darkSpec = s
	}
	lightSpec := LightThemes()[0]
	if s, ok := ByID(lightThemeID); ok && !s.Palette.IsDark {
		lightSpec = s
	}

	var spec Spec
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "light":
		spec = lightSpec
	case "system":
		if systemDark {
			spec = darkSpec
		} else {
			spec = lightSpec
		}
	default:
		spec = darkSpec
	}

	resolvedAccentID := accentPresets[0].ID
	basePalette := spec.Palette
	effectiveAccent := basePalette.Accent
	if p, ok := AccentByID(accentID); ok {
		resolvedAccentID = p.ID
		if p.ID != "theme" {
			if basePalette.IsDark {
				effectiveAccent = p.DarkColor
			} else {
				effectiveAccent = p.LightColor
			}
		}
	} else if customHex, ok := NormalizeCustomAccentHex(accentID); ok {
		resolvedAccentID = customHex
		effectiveAccent = customHex
	}

	accentHue := colorHueDegrees(effectiveAccent)
	accentInPinkOrRose := resolvedAccentID == "pink" || accentHue >= 275 || accentHue <= 20
	basePlanHue := colorHueDegrees(basePalette.PlanAccent)
	basePlanInPinkOrRose := basePlanHue >= 275 || basePlanHue <= 20
	keepDefault := resolvedAccentID != "pink" &&
		HueDeltaDegrees(basePalette.PlanAccent, effectiveAccent) >= 55 &&
		colorRGBDistance(basePalette.PlanAccent, effectiveAccent) >= 0.45 &&
		!(accentInPinkOrRose && basePlanInPinkOrRose)

	safePlan := basePalette.PlanAccent
	if !keepDefault {
		var candidates []string
		if accentInPinkOrRose {
			if basePalette.IsDark {
				candidates = []string{"#7AA2F7", "#38BDF8", "#60A5FA"}
			} else {
				candidates = []string{"#1D4ED8", "#0369A1", "#0E7490"}
			}
		} else {
			candidates = append(candidates, basePalette.PlanAccent)
			if basePalette.IsDark {
				candidates = append(candidates, "#F5C2E7", "#7AA2F7", "#38BDF8", "#4ADE80")
			} else {
				candidates = append(candidates, "#BE185D", "#1D4ED8", "#0369A1", "#0F766E")
			}
		}
		matched := ""
		for _, c := range candidates {
			if HueDeltaDegrees(c, effectiveAccent) >= 55 && colorRGBDistance(c, effectiveAccent) >= 0.45 {
				matched = c
				break
			}
		}
		if matched != "" {
			safePlan = matched
		} else {
			best := candidates[0]
			for _, cur := range candidates[1:] {
				if HueDeltaDegrees(cur, effectiveAccent) > HueDeltaDegrees(best, effectiveAccent) {
					best = cur
				}
			}
			safePlan = best
		}
	}

	resolvedPalette := basePalette
	resolvedPalette.Accent = effectiveAccent
	resolvedPalette.OnAccent = ContrastInkFor(effectiveAccent)
	resolvedPalette.PlanAccent = safePlan
	resolvedPalette.OnPlan = ContrastInkFor(safePlan)

	return ResolvedTheme{
		Spec:     spec,
		Palette:  resolvedPalette,
		Syntax:   spec.Syntax,
		AccentID: resolvedAccentID,
	}
}

// String formats a compact human summary of a resolved theme.
func (r ResolvedTheme) String() string {
	return fmt.Sprintf("%s (%s)", r.Spec.ID, r.AccentID)
}
