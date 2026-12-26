export interface ModexPalette {
  id: string;
  name: string;
  isDark: boolean;
  base: string;
  mantle: string;
  crust: string;
  surface: string;
  overlay: string;
  hairline: string;
  text: string;
  subtext: string;
  accent: string;
  planAccent: string;
  danger: string;
  success: string;
  warning: string;
  caution: string;
  diffAddBg: string;
  diffDelBg: string;
  onAccent: string;
}

export interface SyntaxPalette {
  id: string;
  name: string;
  keyword: string;
  string: string;
  number: string;
  comment: string;
  type: string;
  diffAdd: string;
  diffDel: string;
  diffHunk: string;
  function: string;
  annotation: string;
  operator: string;
}

export interface ModexThemeSpec {
  id: string;
  nameEn: string;
  nameVi: string;
  subtitleEn: string;
  subtitleVi: string;
  palette: ModexPalette;
  syntax: SyntaxPalette;
}

export interface AccentPreset {
  id: string;
  nameEn: string;
  nameVi: string;
  darkColor: string;
  lightColor: string;
}

export type ThemeMode = 'system' | 'dark' | 'light';

interface ThemeParams {
  id: string;
  nameEn: string;
  nameVi: string;
  subtitleEn: string;
  subtitleVi: string;
  isDark: boolean;
  base: string;
  mantle: string;
  crust: string;
  surface: string;
  overlay: string;
  hairline: string;
  text: string;
  subtext: string;
  accent: string;
  planAccent: string;
  danger: string;
  success: string;
  warning: string;
  caution: string;
  keyword: string;
  string: string;
  number: string;
  comment: string;
  type: string;
  diffAdd: string;
  diffDel: string;
  diffHunk: string;
  function: string;
  annotation: string;
  operator: string;
}

export function hexToRgb(hex: string): [number, number, number] {
  const clean = hex.replace('#', '');
  const n = parseInt(clean, 16);
  return [(n >> 16) & 255, (n >> 8) & 255, n & 255];
}

export function rgba(hex: string, alpha: number): string {
  const [r, g, b] = hexToRgb(hex);
  return `rgba(${r}, ${g}, ${b}, ${alpha})`;
}

export function lerpHex(hexA: string, hexB: string, t: number): string {
  const [r1, g1, b1] = hexToRgb(hexA);
  const [r2, g2, b2] = hexToRgb(hexB);
  const r = Math.round(r1 + (r2 - r1) * t);
  const g = Math.round(g1 + (g2 - g1) * t);
  const b = Math.round(b1 + (b2 - b1) * t);
  return `#${((1 << 24) + (r << 16) + (g << 8) + b).toString(16).slice(1).toUpperCase()}`;
}

function relativeLuminance(hex: string): number {
  const [r, g, b] = hexToRgb(hex).map((v) => {
    const s = v / 255;
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

export function contrastRatio(hexA: string, hexB: string): number {
  const la = relativeLuminance(hexA);
  const lb = relativeLuminance(hexB);
  return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05);
}

export function contrastInkFor(background: string, dark = '#11111B', light = '#FFFFFF'): string {
  return contrastRatio(background, dark) >= contrastRatio(background, light) ? dark : light;
}

function colorRgbDistance(a: string, b: string): number {
  const [r1, g1, b1] = hexToRgb(a);
  const [r2, g2, b2] = hexToRgb(b);
  return (Math.abs(r1 - r2) + Math.abs(g1 - g2) + Math.abs(b1 - b2)) / 255;
}

export function colorHueDegrees(hex: string): number {
  const [r, g, b] = hexToRgb(hex).map((v) => v / 255);
  const maxC = Math.max(r, g, b);
  const minC = Math.min(r, g, b);
  const delta = maxC - minC;
  if (delta < 1e-4) return 0;
  let raw = 0;
  if (maxC === r) raw = ((g - b) / delta) % 6;
  else if (maxC === g) raw = (b - r) / delta + 2;
  else raw = (r - g) / delta + 4;
  return (raw * 60 + 360) % 360;
}

export function hueDeltaDegrees(a: string, b: string): number {
  const diff = Math.abs(colorHueDegrees(a) - colorHueDegrees(b));
  return diff > 180 ? 360 - diff : diff;
}

function buildTheme(p: ThemeParams): ModexThemeSpec {
  const alpha = p.isDark ? 0.16 : 0.14;
  return {
    id: p.id,
    nameEn: p.nameEn,
    nameVi: p.nameVi,
    subtitleEn: p.subtitleEn,
    subtitleVi: p.subtitleVi,
    palette: {
      id: p.id,
      name: p.nameEn,
      isDark: p.isDark,
      base: p.base,
      mantle: p.mantle,
      crust: p.crust,
      surface: p.surface,
      overlay: p.overlay,
      hairline: p.hairline,
      text: p.text,
      subtext: p.subtext,
      accent: p.accent,
      planAccent: p.planAccent,
      danger: p.danger,
      success: p.success,
      warning: p.warning,
      caution: p.caution,
      diffAddBg: rgba(p.diffAdd, alpha),
      diffDelBg: rgba(p.diffDel, alpha),
      onAccent: contrastInkFor(p.accent),
    },
    syntax: {
      id: p.id,
      name: p.nameEn,
      keyword: p.keyword,
      string: p.string,
      number: p.number,
      comment: p.comment,
      type: p.type,
      diffAdd: p.diffAdd,
      diffDel: p.diffDel,
      diffHunk: p.diffHunk,
      function: p.function,
      annotation: p.annotation,
      operator: p.operator,
    },
  };
}

export const MODEX_THEMES: ModexThemeSpec[] = [
  // --- 12 Dark Themes ---
  buildTheme({
    id: 'catppuccin-mocha',
    nameEn: 'Catppuccin Mocha',
    nameVi: 'Catppuccin Mocha',
    subtitleEn: 'Default soothing dark slate',
    subtitleVi: 'Nền tối dịu mắt mặc định',
    isDark: true,
    base: '#1E1E2E', mantle: '#181825', crust: '#11111B', surface: '#313244',
    overlay: '#585B70', hairline: '#45475A', text: '#CDD6F4', subtext: '#BAC2DE',
    accent: '#89B4FA', planAccent: '#F5C2E7',
    danger: '#F38BA8', success: '#A6E3A1', warning: '#F9E2AF', caution: '#FAB387',
    keyword: '#CBA6F7', string: '#A6E3A1', number: '#FAB387', comment: '#6C7086',
    type: '#F9E2AF', diffAdd: '#A6E3A1', diffDel: '#F38BA8', diffHunk: '#CBA6F7',
    function: '#89B4FA', annotation: '#F5C2E7', operator: '#89DCEB',
  }),
  buildTheme({
    id: 'github-dark',
    nameEn: 'GitHub Dark',
    nameVi: 'GitHub Dark',
    subtitleEn: 'GitHub dark canvas & crisp blue',
    subtitleVi: 'Nền tối GitHub sắc xanh rõ nét',
    isDark: true,
    base: '#0D1117', mantle: '#161B22', crust: '#090C10', surface: '#21262D',
    overlay: '#484F58', hairline: '#30363D', text: '#F0F6FC', subtext: '#9198A1',
    accent: '#58A6FF', planAccent: '#F778BA',
    danger: '#FF7B72', success: '#56D364', warning: '#E3B341', caution: '#FFA657',
    keyword: '#FF7B72', string: '#A5D6FF', number: '#79C0FF', comment: '#8B949E',
    type: '#FFA657', diffAdd: '#56D364', diffDel: '#FF7B72', diffHunk: '#D2A8FF',
    function: '#D2A8FF', annotation: '#F778BA', operator: '#79C0FF',
  }),
  buildTheme({
    id: 'vscode-dark-plus',
    nameEn: 'VS Code Dark+',
    nameVi: 'VS Code Dark+',
    subtitleEn: 'Classic Visual Studio Code dark',
    subtitleVi: 'Tông tối VS Code quen thuộc',
    isDark: true,
    base: '#1E1E1E', mantle: '#252526', crust: '#141414', surface: '#2D2D30',
    overlay: '#525258', hairline: '#3E3E42', text: '#D4D4D4', subtext: '#A0A0A0',
    accent: '#4FC1FF', planAccent: '#C586C0',
    danger: '#F48771', success: '#89D185', warning: '#DCDCAA', caution: '#CE9178',
    keyword: '#569CD6', string: '#CE9178', number: '#B5CEA8', comment: '#6A9955',
    type: '#4EC9B0', diffAdd: '#89D185', diffDel: '#F48771', diffHunk: '#C586C0',
    function: '#DCDCAA', annotation: '#C586C0', operator: '#9CDCFE',
  }),
  buildTheme({
    id: 'solarized-dark',
    nameEn: 'Solarized Dark',
    nameVi: 'Solarized Dark',
    subtitleEn: 'Balanced teal dark by Ethan Schoonover',
    subtitleVi: 'Nền xanh thẫm Solarized cổ điển',
    isDark: true,
    base: '#002B36', mantle: '#00212B', crust: '#00171F', surface: '#073642',
    overlay: '#586E75', hairline: '#164A57', text: '#D3DFDE', subtext: '#9EB0B0',
    accent: '#268BD2', planAccent: '#EB65A0',
    danger: '#F25C54', success: '#859900', warning: '#B58900', caution: '#CB4B16',
    keyword: '#859900', string: '#2AA198', number: '#D33682', comment: '#657B83',
    type: '#B58900', diffAdd: '#859900', diffDel: '#DC322F', diffHunk: '#6C71C4',
    function: '#268BD2', annotation: '#CB4B16', operator: '#2AA198',
  }),
  buildTheme({
    id: 'solarized-osaka-dark',
    nameEn: 'Solarized Osaka Dark',
    nameVi: 'Solarized Osaka Dark',
    subtitleEn: 'Deep oceanic Neovim craft palette',
    subtitleVi: 'Tông biển sâu Solarized Osaka',
    isDark: true,
    base: '#00141A', mantle: '#00232C', crust: '#000D11', surface: '#083540',
    overlay: '#4B6770', hairline: '#124654', text: '#DCE7E7', subtext: '#99AEAE',
    accent: '#2AA198', planAccent: '#EC4899',
    danger: '#FF6E67', success: '#A3D977', warning: '#E6C07B', caution: '#FF9E64',
    keyword: '#FF8E52', string: '#2AA198', number: '#E37ED0', comment: '#657B83',
    type: '#E6C07B', diffAdd: '#A3D977', diffDel: '#FF6E67', diffHunk: '#8493FF',
    function: '#47A8F5', annotation: '#F472B6', operator: '#4FD6BE',
  }),
  buildTheme({
    id: 'gruvbox-dark',
    nameEn: 'Gruvbox Dark',
    nameVi: 'Gruvbox Dark',
    subtitleEn: 'Warm retro earthy contrast',
    subtitleVi: 'Tông ấm hoài cổ Gruvbox',
    isDark: true,
    base: '#282828', mantle: '#1D2021', crust: '#141617', surface: '#3C3836',
    overlay: '#665C54', hairline: '#504945', text: '#EBDBB2', subtext: '#BDAE93',
    accent: '#83A598', planAccent: '#D3869B',
    danger: '#FC5C49', success: '#B8BB26', warning: '#FABD2F', caution: '#FE8019',
    keyword: '#FB4934', string: '#B8BB26', number: '#D3869B', comment: '#928374',
    type: '#FABD2F', diffAdd: '#B8BB26', diffDel: '#FB4934', diffHunk: '#D3869B',
    function: '#8EC07C', annotation: '#FE8019', operator: '#83A598',
  }),
  buildTheme({
    id: 'tokyo-night',
    nameEn: 'Tokyo Night',
    nameVi: 'Tokyo Night',
    subtitleEn: 'Clean midnight indigo & neon highlights',
    subtitleVi: 'Nền đêm chàm sáng rõ chữ',
    isDark: true,
    base: '#1A1B26', mantle: '#16161E', crust: '#101016', surface: '#24283B',
    overlay: '#565F89', hairline: '#3B4261', text: '#C0CAF5', subtext: '#A9B1D6',
    accent: '#7AA2F7', planAccent: '#F7768E',
    danger: '#F7768E', success: '#9ECE6A', warning: '#E0AF68', caution: '#FF9E64',
    keyword: '#BB9AF7', string: '#9ECE6A', number: '#FF9E64', comment: '#565F89',
    type: '#2AC3DE', diffAdd: '#9ECE6A', diffDel: '#F7768E', diffHunk: '#BB9AF7',
    function: '#7AA2F7', annotation: '#F7768E', operator: '#89DDFF',
  }),
  buildTheme({
    id: 'one-dark-pro',
    nameEn: 'One Dark Pro',
    nameVi: 'One Dark Pro',
    subtitleEn: 'Atom One Dark iconic balance',
    subtitleVi: 'Tông Atom One Dark kinh điển',
    isDark: true,
    base: '#282C34', mantle: '#21252B', crust: '#181A1F', surface: '#333842',
    overlay: '#5C6370', hairline: '#3E4451', text: '#DCE0E8', subtext: '#ABB2BF',
    accent: '#61AFEF', planAccent: '#C678DD',
    danger: '#E5757E', success: '#98C379', warning: '#E5C07B', caution: '#D19A66',
    keyword: '#C678DD', string: '#98C379', number: '#D19A66', comment: '#7F848E',
    type: '#E5C07B', diffAdd: '#98C379', diffDel: '#E06C75', diffHunk: '#C678DD',
    function: '#61AFEF', annotation: '#56B6C2', operator: '#56B6C2',
  }),
  buildTheme({
    id: 'dracula',
    nameEn: 'Dracula',
    nameVi: 'Dracula',
    subtitleEn: 'Signature purple, pink & mint',
    subtitleVi: 'Sắc tím Dracula rực rỡ',
    isDark: true,
    base: '#282A36', mantle: '#21222C', crust: '#191A21', surface: '#343746',
    overlay: '#6272A4', hairline: '#44475A', text: '#F8F8F2', subtext: '#B8BDDD',
    accent: '#BD93F9', planAccent: '#FF79C6',
    danger: '#FF5555', success: '#50FA7B', warning: '#F1FA8C', caution: '#FFB86C',
    keyword: '#FF79C6', string: '#F1FA8C', number: '#BD93F9', comment: '#6272A4',
    type: '#8BE9FD', diffAdd: '#50FA7B', diffDel: '#FF5555', diffHunk: '#BD93F9',
    function: '#50FA7B', annotation: '#FF79C6', operator: '#8BE9FD',
  }),
  buildTheme({
    id: 'nord',
    nameEn: 'Nord',
    nameVi: 'Nord',
    subtitleEn: 'Arctic frost muted blue palette',
    subtitleVi: 'Tông băng Bắc Âu dịu mắt',
    isDark: true,
    base: '#2E3440', mantle: '#242933', crust: '#1B1F27', surface: '#3B4252',
    overlay: '#616E88', hairline: '#4C566A', text: '#ECEFF4', subtext: '#D8DEE9',
    accent: '#88C0D0', planAccent: '#C09AB9',
    danger: '#E4828A', success: '#A3BE8C', warning: '#EBCB8B', caution: '#D08770',
    keyword: '#81A1C1', string: '#A3BE8C', number: '#B48EAD', comment: '#616E88',
    type: '#8FBCBB', diffAdd: '#A3BE8C', diffDel: '#BF616A', diffHunk: '#B48EAD',
    function: '#88C0D0', annotation: '#D08770', operator: '#81A1C1',
  }),
  buildTheme({
    id: 'rose-pine',
    nameEn: 'Rosé Pine',
    nameVi: 'Rosé Pine',
    subtitleEn: 'Soho pine darkness with warm iris & rose',
    subtitleVi: 'Nền tối ấm phối tím oải hương',
    isDark: true,
    base: '#191724', mantle: '#1F1D2E', crust: '#12101A', surface: '#26233A',
    overlay: '#6E6A86', hairline: '#403D52', text: '#E0DEF4', subtext: '#B5B0CF',
    accent: '#C4A7E7', planAccent: '#EBBCBA',
    danger: '#EB6F92', success: '#9CCFD8', warning: '#F6C177', caution: '#EA9A97',
    keyword: '#31748F', string: '#F6C177', number: '#C4A7E7', comment: '#6E6A86',
    type: '#9CCFD8', diffAdd: '#9CCFD8', diffDel: '#EB6F92', diffHunk: '#C4A7E7',
    function: '#EBBCBA', annotation: '#EA9A97', operator: '#9CCFD8',
  }),
  buildTheme({
    id: 'oled-black',
    nameEn: 'OLED Pure Black',
    nameVi: 'Đen Thuần OLED',
    subtitleEn: 'True #000000 canvas with sharp hairlines',
    subtitleVi: 'Nền đen tuyệt đối cho màn AMOLED',
    isDark: true,
    base: '#000000', mantle: '#0C0C10', crust: '#000000', surface: '#17171F',
    overlay: '#5C6275', hairline: '#2A2B36', text: '#F4F6FB', subtext: '#A7B0C4',
    accent: '#89B4FA', planAccent: '#F5C2E7',
    danger: '#F38BA8', success: '#A6E3A1', warning: '#F9E2AF', caution: '#FAB387',
    keyword: '#CBA6F7', string: '#A6E3A1', number: '#FAB387', comment: '#747B8F',
    type: '#F9E2AF', diffAdd: '#A6E3A1', diffDel: '#F38BA8', diffHunk: '#CBA6F7',
    function: '#89B4FA', annotation: '#F5C2E7', operator: '#89DCEB',
  }),
  // --- 7 Light Themes ---
  buildTheme({
    id: 'catppuccin-latte',
    nameEn: 'Catppuccin Latte',
    nameVi: 'Catppuccin Latte',
    subtitleEn: 'Warm soft daylight slate',
    subtitleVi: 'Nền sáng dịu nhẹ Catppuccin',
    isDark: false,
    base: '#EFF1F5', mantle: '#E6E9EF', crust: '#DCE0E8', surface: '#CCD0DA',
    overlay: '#7C7F93', hairline: '#ACB0BE', text: '#1F2335', subtext: '#4C4F69',
    accent: '#1E66F5', planAccent: '#AE1F79',
    danger: '#D20F39', success: '#177E39', warning: '#A96700', caution: '#CF4C10',
    keyword: '#8839EF', string: '#40A02B', number: '#FE640B', comment: '#6C6F85',
    type: '#DF8E1D', diffAdd: '#177E39', diffDel: '#D20F39', diffHunk: '#8839EF',
    function: '#1E66F5', annotation: '#AE1F79', operator: '#04A5E5',
  }),
  buildTheme({
    id: 'github-light',
    nameEn: 'GitHub Light',
    nameVi: 'GitHub Light',
    subtitleEn: 'Crisp white paper & GitHub blue',
    subtitleVi: 'Nền trắng sáng GitHub sắc nét',
    isDark: false,
    base: '#FFFFFF', mantle: '#F6F8FA', crust: '#EAEEF2', surface: '#E7ECF2',
    overlay: '#6E7781', hairline: '#D0D7DE', text: '#1F2328', subtext: '#57606A',
    accent: '#0969DA', planAccent: '#BF3989',
    danger: '#CF222E', success: '#1A7F37', warning: '#9A6700', caution: '#BC4C00',
    keyword: '#CF222E', string: '#0A3069', number: '#0550AE', comment: '#6E7781',
    type: '#953800', diffAdd: '#1A7F37', diffDel: '#CF222E', diffHunk: '#8250DF',
    function: '#8250DF', annotation: '#BF3989', operator: '#0550AE',
  }),
  buildTheme({
    id: 'vscode-light-plus',
    nameEn: 'VS Code Light+',
    nameVi: 'VS Code Light+',
    subtitleEn: 'Visual Studio Code crisp daylight',
    subtitleVi: 'Tông sáng VS Code rõ chữ',
    isDark: false,
    base: '#FFFFFF', mantle: '#F3F3F3', crust: '#E5E5E5', surface: '#E2E6ED',
    overlay: '#71717A', hairline: '#D4D4D8', text: '#1B1B1E', subtext: '#52525B',
    accent: '#005FB8', planAccent: '#AF00DB',
    danger: '#C72E0F', success: '#16825D', warning: '#8F6B00', caution: '#B35900',
    keyword: '#0000FF', string: '#A31515', number: '#098658', comment: '#008000',
    type: '#267F99', diffAdd: '#16825D', diffDel: '#C72E0F', diffHunk: '#AF00DB',
    function: '#795E26', annotation: '#AF00DB', operator: '#0451A5',
  }),
  buildTheme({
    id: 'solarized-light',
    nameEn: 'Solarized Light',
    nameVi: 'Solarized Light',
    subtitleEn: 'Warm cream paper with crisp slate ink',
    subtitleVi: 'Giấy kem ấm Solarized Light',
    isDark: false,
    base: '#FDF6E3', mantle: '#F2EBD7', crust: '#E6DEC6', surface: '#E0D7BD',
    overlay: '#728184', hairline: '#C9C0A6', text: '#1E373E', subtext: '#4F6267',
    accent: '#0B6FB8', planAccent: '#C22D74',
    danger: '#CB2B28', success: '#557D00', warning: '#9C7200', caution: '#C14210',
    keyword: '#6B8400', string: '#147E76', number: '#C22D74', comment: '#657B83',
    type: '#9C7200', diffAdd: '#557D00', diffDel: '#CB2B28', diffHunk: '#595EC2',
    function: '#0B6FB8', annotation: '#C14210', operator: '#147E76',
  }),
  buildTheme({
    id: 'solarized-osaka-light',
    nameEn: 'Solarized Osaka Light',
    nameVi: 'Solarized Osaka Light',
    subtitleEn: 'Clean daylight counterpart to Osaka Dark',
    subtitleVi: 'Bản nền sáng hài hòa của Osaka',
    isDark: false,
    base: '#FAF4E4', mantle: '#F0E8D2', crust: '#E4DABF', surface: '#DCD1B5',
    overlay: '#6D7B7E', hairline: '#C5B99C', text: '#16333B', subtext: '#495B60',
    accent: '#0F7C73', planAccent: '#BF2470',
    danger: '#C8342F', success: '#2D7E3A', warning: '#9E6B00', caution: '#C24914',
    keyword: '#BF4916', string: '#0F7C73', number: '#C82F7A', comment: '#6A7D82',
    type: '#9A6E00', diffAdd: '#2D7E3A', diffDel: '#C8342F', diffHunk: '#555CCB',
    function: '#0D69AD', annotation: '#C82F7A', operator: '#0F7C73',
  }),
  buildTheme({
    id: 'gruvbox-light',
    nameEn: 'Gruvbox Light',
    nameVi: 'Gruvbox Light',
    subtitleEn: 'Warm parchment retro contrasts',
    subtitleVi: 'Giấy ngà ấm Gruvbox',
    isDark: false,
    base: '#FBF1C7', mantle: '#F2E5BC', crust: '#E7D7A7', surface: '#DECBA0',
    overlay: '#7C6F64', hairline: '#C6B68E', text: '#282828', subtext: '#504945',
    accent: '#076678', planAccent: '#8F3F71',
    danger: '#9D0006', success: '#687A08', warning: '#A46A09', caution: '#AF3A03',
    keyword: '#9D0006', string: '#687A08', number: '#8F3F71', comment: '#7C6F64',
    type: '#A46A09', diffAdd: '#687A08', diffDel: '#9D0006', diffHunk: '#8F3F71',
    function: '#427B58', annotation: '#AF3A03', operator: '#076678',
  }),
  buildTheme({
    id: 'rose-pine-dawn',
    nameEn: 'Rosé Pine Dawn',
    nameVi: 'Rosé Pine Dawn',
    subtitleEn: 'Warm dawn paper with muted pine accents',
    subtitleVi: 'Sắc giấy bình minh dịu nhẹ',
    isDark: false,
    base: '#FAF4ED', mantle: '#F2E9DE', crust: '#E8DDD0', surface: '#DFD5E1',
    overlay: '#797593', hairline: '#C6BDD2', text: '#3E3A5A', subtext: '#5C5877',
    accent: '#286983', planAccent: '#9E3654',
    danger: '#9E3654', success: '#286983', warning: '#AA6812', caution: '#BE5855',
    keyword: '#286983', string: '#AA6812', number: '#7E6699', comment: '#797593',
    type: '#56949F', diffAdd: '#286983', diffDel: '#9E3654', diffHunk: '#7E6699',
    function: '#AE5254', annotation: '#7E6699', operator: '#286983',
  }),
];

export const ACCENT_PRESETS: AccentPreset[] = [
  { id: 'theme', nameEn: 'Theme default', nameVi: 'Theo theme', darkColor: '', lightColor: '' },
  { id: 'blue', nameEn: 'Blue', nameVi: 'Xanh dương', darkColor: '#89B4FA', lightColor: '#1E66F5' },
  { id: 'cyan', nameEn: 'Cyan', nameVi: 'Xanh ngọc', darkColor: '#38BDF8', lightColor: '#0369A1' },
  { id: 'green', nameEn: 'Green', nameVi: 'Xanh lá', darkColor: '#4ADE80', lightColor: '#15803D' },
  { id: 'amber', nameEn: 'Amber', nameVi: 'Vàng hổ phách', darkColor: '#FBBF24', lightColor: '#A16207' },
  { id: 'orange', nameEn: 'Orange', nameVi: 'Cam', darkColor: '#FB923C', lightColor: '#C2410C' },
  { id: 'pink', nameEn: 'Pink', nameVi: 'Hồng', darkColor: '#F472B6', lightColor: '#BE185D' },
  { id: 'purple', nameEn: 'Purple', nameVi: 'Tím', darkColor: '#C084FC', lightColor: '#7E22CE' },
  { id: 'red', nameEn: 'Red', nameVi: 'Đỏ', darkColor: '#F87171', lightColor: '#B91C1C' },
];

export function themeSpecById(themeId: string): ModexThemeSpec {
  const norm = themeId.trim().toLowerCase();
  return MODEX_THEMES.find((t) => t.id === norm) ?? MODEX_THEMES[0];
}

export function resolveActiveThemeId(
  mode: ThemeMode,
  darkThemeId: string,
  lightThemeId: string,
  systemIsDark: boolean,
): string {
  const darkSpec = MODEX_THEMES.find((t) => t.id === darkThemeId && t.palette.isDark) ?? MODEX_THEMES.find((t) => t.palette.isDark)!;
  const lightSpec = MODEX_THEMES.find((t) => t.id === lightThemeId && !t.palette.isDark) ?? MODEX_THEMES.find((t) => !t.palette.isDark)!;
  if (mode === 'dark') return darkSpec.id;
  if (mode === 'light') return lightSpec.id;
  return systemIsDark ? darkSpec.id : lightSpec.id;
}

export interface AccentHarmony {
  warm: string;
  cool: string;
  triadic: string;
}

export function normalizeCustomAccentHex(raw: string): string | null {
  if (typeof raw !== 'string' || /[\r\n\0]/.test(raw)) return null;
  const s = raw.trim();
  if (!/^#[0-9a-fA-F]{6}$/.test(s)) return null;
  return s.toUpperCase();
}

export function rgbToHsl(hex: string): [number, number, number] {
  const [ri, gi, bi] = hexToRgb(hex);
  const r = ri / 255;
  const g = gi / 255;
  const b = bi / 255;
  const maxC = Math.max(r, g, b);
  const minC = Math.min(r, g, b);
  const l = (maxC + minC) / 2;
  const delta = maxC - minC;
  if (delta < 1e-6) return [0, 0, l];
  const s = delta / (1 - Math.abs(2 * l - 1));
  let h = 0;
  if (maxC === r) h = ((g - b) / delta) % 6;
  else if (maxC === g) h = (b - r) / delta + 2;
  else h = (r - g) / delta + 4;
  return [(h * 60 + 360) % 360, s, l];
}

export function hslToHex(h: number, s: number, l: number): string {
  const hue = ((h % 360) + 360) % 360;
  const sat = Math.max(0, Math.min(1, s));
  const lig = Math.max(0, Math.min(1, l));
  const c = (1 - Math.abs(2 * lig - 1)) * sat;
  const x = c * (1 - Math.abs(((hue / 60) % 2) - 1));
  const m = lig - c / 2;
  let r = 0;
  let g = 0;
  let b = 0;
  if (hue < 60) {
    r = c;
    g = x;
  } else if (hue < 120) {
    r = x;
    g = c;
  } else if (hue < 180) {
    g = c;
    b = x;
  } else if (hue < 240) {
    g = x;
    b = c;
  } else if (hue < 300) {
    r = x;
    b = c;
  } else {
    r = c;
    b = x;
  }
  const toByte = (v: number) => Math.max(0, Math.min(255, Math.round((v + m) * 255)));
  return `#${((1 << 24) + (toByte(r) << 16) + (toByte(g) << 8) + toByte(b)).toString(16).slice(1).toUpperCase()}`;
}

function circularHueDistance(a: number, b: number): number {
  const diff = Math.abs(((a - b) % 360 + 360) % 360);
  return diff > 180 ? 360 - diff : diff;
}

function clampAuroraCompanion(hue: number, baseSat: number, baseLig: number, isDark: boolean, soften = 1): string {
  const normHue = ((hue % 360) + 360) % 360;
  const isNearNeutral = baseSat < 0.08;
  const inBrownZone = normHue >= 20 && normHue <= 58;
  let sat: number;
  let lig: number;
  if (isNearNeutral) {
    sat = isDark ? 0.28 : 0.24;
    lig = isDark ? 0.64 : 0.54;
  } else if (isDark) {
    sat = Math.max(inBrownZone ? 0.56 : 0.42, Math.min(0.78, baseSat * soften));
    lig = Math.max(inBrownZone ? 0.62 : 0.56, Math.min(0.74, baseLig * 0.96 + 0.04));
  } else {
    sat = Math.max(inBrownZone ? 0.50 : 0.38, Math.min(0.72, baseSat * soften));
    lig = Math.max(inBrownZone ? 0.50 : 0.42, Math.min(0.62, baseLig * 0.92 + 0.06));
  }
  return hslToHex(normHue, sat, lig);
}

/**
 * Derives three harmonic companion colors for an accent hex:
 * two analogous shifts (-38° / +44°, ordered into warm & cool neighbors)
 * plus a softened triadic tint (+136°), clamped so dark/light auroras stay lush
 * without drifting into muddy browns or harsh neons.
 */
export function deriveAccentHarmony(accentHex: string, isDark: boolean): AccentHarmony {
  const safeHex = normalizeCustomAccentHex(accentHex) ?? (isDark ? '#89B4FA' : '#1E66F5');
  const [h, s, l] = rgbToHsl(safeHex);
  const shiftMinus = (h - 38 + 360) % 360;
  const shiftPlus = (h + 44) % 360;
  const minusIsWarmer = circularHueDistance(shiftMinus, 20) <= circularHueDistance(shiftPlus, 20);
  const warmHue = minusIsWarmer ? shiftMinus : shiftPlus;
  const coolHue = minusIsWarmer ? shiftPlus : shiftMinus;
  const triadicHue = (h + 136) % 360;
  return {
    warm: clampAuroraCompanion(warmHue, s, l, isDark, 0.96),
    cool: clampAuroraCompanion(coolHue, s, l, isDark, 1.0),
    triadic: clampAuroraCompanion(triadicHue, s, l, isDark, 0.82),
  };
}

export function resolveThemeAndSyntax(themeId: string, accentId = 'theme'): { palette: ModexPalette; syntax: SyntaxPalette } {
  const spec = themeSpecById(themeId);
  const basePalette = spec.palette;
  const preset = ACCENT_PRESETS.find((a) => a.id === accentId.trim().toLowerCase());
  const customHex = preset ? null : normalizeCustomAccentHex(accentId);
  const resolvedAccentId = preset ? preset.id : customHex ? customHex : ACCENT_PRESETS[0].id;
  const effectiveAccent = preset
    ? preset.id === 'theme'
      ? basePalette.accent
      : basePalette.isDark
        ? preset.darkColor
        : preset.lightColor
    : customHex ?? basePalette.accent;

  const accentHue = colorHueDegrees(effectiveAccent);
  const accentInPinkOrRose = resolvedAccentId === 'pink' || accentHue >= 275 || accentHue <= 20;
  const basePlanHue = colorHueDegrees(basePalette.planAccent);
  const basePlanInPinkOrRose = basePlanHue >= 275 || basePlanHue <= 20;
  const keepDefault =
    resolvedAccentId !== 'pink' &&
    hueDeltaDegrees(basePalette.planAccent, effectiveAccent) >= 55 &&
    colorRgbDistance(basePalette.planAccent, effectiveAccent) >= 0.45 &&
    !(accentInPinkOrRose && basePlanInPinkOrRose);

  let safePlanAccent = basePalette.planAccent;
  if (!keepDefault) {
    const candidates = accentInPinkOrRose
      ? basePalette.isDark
        ? ['#7AA2F7', '#38BDF8', '#60A5FA']
        : ['#1D4ED8', '#0369A1', '#0E7490']
      : [
          basePalette.planAccent,
          ...(basePalette.isDark
            ? ['#F5C2E7', '#7AA2F7', '#38BDF8', '#4ADE80']
            : ['#BE185D', '#1D4ED8', '#0369A1', '#0F766E']),
        ];
    const matched = candidates.find(
      (c) => hueDeltaDegrees(c, effectiveAccent) >= 55 && colorRgbDistance(c, effectiveAccent) >= 0.45,
    );
    if (matched) {
      safePlanAccent = matched;
    } else {
      safePlanAccent = candidates.reduce((best, cur) =>
        hueDeltaDegrees(cur, effectiveAccent) > hueDeltaDegrees(best, effectiveAccent) ? cur : best,
      );
    }
  }

  return {
    palette: {
      ...basePalette,
      accent: effectiveAccent,
      onAccent: contrastInkFor(effectiveAccent),
      planAccent: safePlanAccent,
    },
    syntax: spec.syntax,
  };
}
