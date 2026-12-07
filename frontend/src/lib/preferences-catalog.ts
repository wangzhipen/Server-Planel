// The names, descriptions and swatches the Appearance settings show for each
// theme, backdrop, photograph, accent and AI answer style. Only the settings
// page needs them, so they stay out of the first load; preferences.ts keeps
// what applying a preference needs. A test keeps the two lists the same.
import type { AccentName, AIAnswerStyle, BackdropKind, BackdropName, PaletteName, ThemeSet } from "@/lib/preferences";

/** The kinds of backdrop theme (styles/backdrops.css), in gallery order. A
 * theme set ("style") is a whole look: it brings its own colours, artwork,
 * heading font and card style, and the palette steps aside while it is on. */
export const backdropKinds: Record<BackdropKind, { label: [string, string]; description: [string, string] }> = {
  style: { label: ["主题套装", "Theme sets"], description: ["整套换装：配色、插画、标题字体和卡片样式一起变，全局生效", "A whole look: colours, artwork, heading font and card style change together, everywhere"] },
  gradient: { label: ["流光渐变", "Gradients"], description: ["柔和的多色光晕，安静不抢眼", "Soft glows of several colours, calm and quiet"] },
  glass: { label: ["毛玻璃", "Frosted glass"], description: ["半透明卡片浮在色彩之上，更有层次", "Translucent cards floating over colour"] },
  scenery: { label: ["风景插画", "Scenery"], description: ["远山、海浪的剪影，像一扇窗", "Silhouettes of hills and waves, like a window"] },
  pattern: { label: ["几何纹理", "Patterns"], description: ["网格与等高线，工程感十足", "Grids and contour lines, an engineer's desk"] },
};

export const backdrops: Record<BackdropName, { kind: BackdropKind; label: [string, string]; description?: [string, string] }> = {
  shanshui: { kind: "style", label: ["中式山水", "Ink landscape"], description: ["宣纸底色、水墨远山与朱砂印章，宋体标题，方正卡片", "Rice paper, ink-wash hills and a red seal; serif headings and squared cards"] },
  ins: { kind: "style", label: ["ins 简约", "Minimal"], description: ["奶油米色、拱门与线条插画，衬线标题，大圆角胶囊按钮", "Cream and sand, arches and line drawings; serif headings, round cards and pill buttons"] },
  nature: { kind: "style", label: ["自然风光", "Nature"], description: ["雪山、松林与湖面，夜间切换星空，清新绿色卡片", "Snowy peaks, pine forest and a lake, a starry night in dark; fresh green cards"] },
  aurora: { kind: "gradient", label: ["极光", "Aurora"] },
  dusk: { kind: "gradient", label: ["暮色", "Dusk"] },
  frost: { kind: "glass", label: ["冰晶", "Frost"] },
  neon: { kind: "glass", label: ["霓虹", "Neon"] },
  mountains: { kind: "scenery", label: ["远山", "Mountains"] },
  waves: { kind: "scenery", label: ["海浪", "Waves"] },
  blueprint: { kind: "pattern", label: ["蓝图", "Blueprint"] },
  topo: { kind: "pattern", label: ["等高线", "Contours"] },
};

/** The photographs behind the theme sets (web/static/backdrops, from
 * Unsplash under its free licence), each with the set and the mode it was
 * picked for; any of them can go behind any set. */
export const backdropPhotos: Record<string, { set: ThemeSet; tone: "light" | "dark"; label: [string, string]; color: string }> = {
  s1: { set: "shanshui", tone: "light", label: ["雾中喀斯特与村落", "Misty karst and village"], color: "#8d9792" },
  s2: { set: "shanshui", tone: "light", label: ["雾山倒影", "Misty hills on the river"], color: "#8498a0" },
  s3: { set: "shanshui", tone: "light", label: ["漓江河湾", "Karst river bend"], color: "#858d87" },
  s4: { set: "shanshui", tone: "light", label: ["桂林山谷", "Guilin valley"], color: "#7c7b71" },
  s5: { set: "shanshui", tone: "light", label: ["雾中河谷", "Misty river valley"], color: "#94a6ab" },
  s6: { set: "shanshui", tone: "light", label: ["黑白雾峰", "Ink-black peaks in mist"], color: "#5e615f" },
  s7: { set: "shanshui", tone: "light", label: ["云雾群峰", "Peaks in cloud"], color: "#646765" },
  s8: { set: "shanshui", tone: "light", label: ["云海山峰", "Peaks above a sea of cloud"], color: "#98a8b2" },
  s9: { set: "shanshui", tone: "light", label: ["晚霞云海", "Pink sea of cloud"], color: "#896e72" },
  s10: { set: "shanshui", tone: "light", label: ["松与山峰", "Pine and peak"], color: "#7f898d" },
  s11: { set: "shanshui", tone: "light", label: ["晨光喀斯特", "Karst at first light"], color: "#92918d" },
  s12: { set: "shanshui", tone: "light", label: ["云海日出", "Sunrise over cloud"], color: "#939389" },
  sd1: { set: "shanshui", tone: "dark", label: ["黄昏喀斯特", "Karst at dusk"], color: "#444239" },
  sd2: { set: "shanshui", tone: "dark", label: ["山影湖面", "Hills over dark water"], color: "#5b6060" },
  sd3: { set: "shanshui", tone: "dark", label: ["金色喀斯特", "Golden karst"], color: "#867555" },
  sd4: { set: "shanshui", tone: "dark", label: ["山河剪影", "River among dark peaks"], color: "#656768" },
  i1: { set: "ins", tone: "light", label: ["白色波纹", "White waves"], color: "#d9cdba" },
  i2: { set: "ins", tone: "light", label: ["米色沙纹光影", "Sand and soft shadow"], color: "#e8e0ca" },
  i3: { set: "ins", tone: "light", label: ["米色层叠", "Layered beige"], color: "#97836c" },
  i4: { set: "ins", tone: "light", label: ["中性曲面", "Neutral curves"], color: "#c8c2bd" },
  i5: { set: "ins", tone: "light", label: ["米色展台", "Beige plinths"], color: "#d7c7ab" },
  i6: { set: "ins", tone: "light", label: ["干麦穗", "Dried wheat"], color: "#a4a182" },
  i7: { set: "ins", tone: "light", label: ["白掌", "Peace lily"], color: "#ced2bb" },
  i8: { set: "ins", tone: "light", label: ["简约客厅", "Quiet living room"], color: "#aca49b" },
  i9: { set: "ins", tone: "light", label: ["米墙斜影", "Shadow on a beige wall"], color: "#82776c" },
  i10: { set: "ins", tone: "light", label: ["植物投影", "Leaf shadows"], color: "#c4bcab" },
  i11: { set: "ins", tone: "light", label: ["阳光墙面", "Sunlit wall"], color: "#5d4227" },
  i12: { set: "ins", tone: "light", label: ["沙丘纹理", "Dune ripples"], color: "#b3b0a6" },
  id1: { set: "ins", tone: "dark", label: ["牛皮纸", "Kraft paper"], color: "#a6998a" },
  id2: { set: "ins", tone: "dark", label: ["叶影墙", "Leaf-shadow wall"], color: "#232a13" },
  id3: { set: "ins", tone: "dark", label: ["石墙光影", "Light on stone"], color: "#826a4f" },
  id4: { set: "ins", tone: "dark", label: ["暗调沙丘", "Dune in shadow"], color: "#342b24" },
  n1: { set: "nature", tone: "light", label: ["蓝湖群山", "Blue lake and peaks"], color: "#517981" },
  n2: { set: "nature", tone: "light", label: ["落叶松湖", "Larch lake"], color: "#547a7a" },
  n3: { set: "nature", tone: "light", label: ["班夫", "Banff"], color: "#898261" },
  n4: { set: "nature", tone: "light", label: ["湖上独木舟", "Canoes on the lake"], color: "#82938c" },
  n5: { set: "nature", tone: "light", label: ["松林碧湖", "Pines and green lake"], color: "#5a9599" },
  n6: { set: "nature", tone: "light", label: ["冰川湖野花", "Glacier lake and flowers"], color: "#524f48" },
  n7: { set: "nature", tone: "light", label: ["雪山静湖", "Snow peaks and still lake"], color: "#8f989a" },
  n8: { set: "nature", tone: "light", label: ["雾山森林湖", "Misty forest lake"], color: "#5e5e54" },
  n9: { set: "nature", tone: "light", label: ["蓝天湖山", "Lake under blue sky"], color: "#5f696f" },
  nd1: { set: "nature", tone: "dark", label: ["星空雪山", "Snow peaks under stars"], color: "#3e4d6a" },
  nd2: { set: "nature", tone: "dark", label: ["星空雪峰", "Starlit ridge"], color: "#0e1920" },
  nd3: { set: "nature", tone: "dark", label: ["冰山星夜", "Ice peaks at night"], color: "#404a6d" },
  nd4: { set: "nature", tone: "dark", label: ["星夜山影", "Night ridge"], color: "#203849" },
  nd5: { set: "nature", tone: "dark", label: ["半穹顶星空", "Half Dome at night"], color: "#0b3a46" },
  nd6: { set: "nature", tone: "dark", label: ["阿尔卑斯星夜", "Alps under stars"], color: "#27282b" },
  nd7: { set: "nature", tone: "dark", label: ["星河群山", "Milky Way peaks"], color: "#0c1924" },
  nd8: { set: "nature", tone: "dark", label: ["雪山星夜", "Snowy peak at night"], color: "#1d1e45" },
};

/** AI answer surfaces (index.css .ai-answer[data-ai-answer]). */
export const aiAnswerStyles: Record<AIAnswerStyle, { label: [string, string]; description: [string, string] }> = {
  tinted: { label: ["主题色衬底", "Tinted"], description: ["随主题色变化的柔和底色（默认）", "A soft ground in the theme's colour (default)"] },
  paper: { label: ["纸张", "Paper"], description: ["暖色纸面，适合长时间阅读", "A warm page, easy on long reads"] },
  outline: { label: ["描边卡片", "Card"], description: ["卡片底色加左侧色条", "Card colour with an accent bar"] },
  plain: { label: ["无背景", "Plain"], description: ["直接写在页面上", "Straight on the page"] },
};

/** The panel themes (index.css :root[data-palette]); swatches are page, card, accent, text. */
export const palettes: Record<PaletteName, { label: [string, string]; description: [string, string]; light: [string, string, string, string]; dark: [string, string, string, string] }> = {
  stone: { label: ["暖石", "Warm stone"], description: ["米灰底色、鼠尾草绿点缀、大圆角，安静温和（默认）", "Beige-grey ground, sage accent, large corners (default)"], light: ["#f3f1ec", "#fbfaf7", "#5b7f6a", "#2b2a26"], dark: ["#191816", "#22201c", "#86ab95", "#e6e2da"] },
  ocean: { label: ["海湾", "Ocean"], description: ["冷调蓝灰、清透湖蓝，适合长时间盯监控", "Cool blue-grey with a clear blue accent"], light: ["#eef2f6", "#f9fbfc", "#2b6fba", "#1d2530"], dark: ["#101620", "#171e29", "#5ca3eb", "#dfe6ee"] },
  graphite: { label: ["石墨", "Graphite"], description: ["中性灰阶、青绿点缀、小圆角，干练利落", "Neutral greys, teal accent, crisp small corners"], light: ["#f1f2f3", "#fdfdfd", "#257e7a", "#1f2228"], dark: ["#131416", "#1b1c1f", "#45c1b5", "#e4e5e8"] },
  sakura: { label: ["樱粉", "Sakura"], description: ["淡粉底色、蔷薇点缀、更圆润的卡片", "Soft rose ground, rose accent, rounder cards"], light: ["#f7f0f1", "#fdf9fa", "#bd4263", "#30262a"], dark: ["#191416", "#231c1f", "#e8889f", "#ecdfe2"] },
  forest: { label: ["森林", "Forest"], description: ["奶油底色、常青文字、琥珀色强调", "Cream ground, evergreen text, amber accent"], light: ["#f4f4ee", "#fcfcf8", "#bf6c17", "#1b2721"], dark: ["#111814", "#18211c", "#ecaa48", "#e3e5d9"] },
};

/** HSL triplets for --primary in light and dark mode (sage is the stylesheet default). */
export const accents: Record<AccentName, { label: [string, string]; light: string; dark: string; swatch: string }> = {
  sage: { label: ["鼠尾草绿", "Sage"], light: "145 18% 42%", dark: "145 22% 58%", swatch: "#5b7f6a" },
  blue: { label: ["湖蓝", "Blue"], light: "215 48% 48%", dark: "215 60% 68%", swatch: "#3f6fb5" },
  indigo: { label: ["靛紫", "Indigo"], light: "237 46% 56%", dark: "237 62% 75%", swatch: "#5a5fc4" },
  teal: { label: ["青碧", "Teal"], light: "185 48% 35%", dark: "184 36% 59%", swatch: "#2f7f86" },
  amber: { label: ["琥珀", "Amber"], light: "35 60% 41%", dark: "36 60% 62%", swatch: "#a8742a" },
  rose: { label: ["蔷薇", "Rose"], light: "348 38% 50%", dark: "349 58% 71%", swatch: "#b04f63" },
  slate: { label: ["石墨", "Slate"], light: "214 13% 38%", dark: "214 14% 65%", swatch: "#55606e" },
};
