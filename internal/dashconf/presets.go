package dashconf

// presets holds every preset's light and dark colors. bg is the ground the
// page's cards lie on (app.css, --card), so in light it is darker than bg2 (D319).
// The eight hues are the theme's own, darker or paler where it would be too
// faint as text.
var presets = map[string][2]map[string]string{
	"wall": {
		{"bg": "#EAE8EF", "bg2": "#F3F1F7", "sel": "#DCD9E6", "border": "#C9C5D4", "text": "#23212B", "muted": "#575266", "accent": "#A30D5B",
			"red": "#A3131B", "orange": "#B64000", "yellow": "#7A4D00", "green": "#1D6B3C", "cyan": "#00756D", "blue": "#4A3AC9", "purple": "#5B3FD0", "magenta": "#C71370"},
		{"bg": "#17161C", "bg2": "#25232E", "sel": "#35323F", "border": "#45414F", "text": "#EFEDF5", "muted": "#B4AFC4", "accent": "#FF9CCB",
			"red": "#FF918B", "orange": "#FFB07A", "yellow": "#FFD35C", "green": "#7FD49B", "cyan": "#6FD6CB", "blue": "#B9B0FF", "purple": "#C9A8FF", "magenta": "#FF9CCB"},
	},
	"flexoki": {
		{"bg": "#E6E4D9", "bg2": "#F2F0E5", "sel": "#D6D4C8", "border": "#C4C2B6", "text": "#100F0F", "muted": "#575653", "accent": "#9D4310",
			"red": "#A02B24", "orange": "#A54812", "yellow": "#6E5300", "green": "#4C6006", "cyan": "#1E6E67", "blue": "#205EA6", "purple": "#5E409D", "magenta": "#A02F6F"},
		{"bg": "#100F0F", "bg2": "#1C1B1A", "sel": "#282726", "border": "#403E3C", "text": "#CECDC3", "muted": "#918F8A", "accent": "#DA702C",
			"red": "#E57A6E", "orange": "#DA702C", "yellow": "#D0A215", "green": "#879A39", "cyan": "#3AA99F", "blue": "#5B9BD1", "purple": "#9083CA", "magenta": "#D26A9F"},
	},
	"catppuccin": {
		{"bg": "#DCE0E8", "bg2": "#E6E9EF", "sel": "#CCD0DA", "border": "#BCC0CC", "text": "#4C4F69", "muted": "#5C5F77", "accent": "#A84207",
			"red": "#C10E34", "orange": "#A84207", "yellow": "#8A5812", "green": "#2D701E", "cyan": "#116C71", "blue": "#1A58D3", "purple": "#7D34DC", "magenta": "#91497E"},
		{"bg": "#11111B", "bg2": "#1E1E2E", "sel": "#313244", "border": "#45475A", "text": "#CDD6F4", "muted": "#A6ADC8", "accent": "#FAB387",
			"red": "#F38BA8", "orange": "#FAB387", "yellow": "#F9E2AF", "green": "#A6E3A1", "cyan": "#94E2D5", "blue": "#89B4FA", "purple": "#CBA6F7", "magenta": "#F5C2E7"},
	},
	"gruvbox": {
		{"bg": "#EBDBB2", "bg2": "#FBF1C7", "sel": "#D5C4A1", "border": "#BDAE93", "text": "#3C3836", "muted": "#665C54", "accent": "#AC3903",
			"red": "#9D0006", "orange": "#9E450A", "yellow": "#82550E", "green": "#66610C", "cyan": "#456846", "blue": "#076678", "purple": "#8F3F71", "magenta": "#8A4C69"},
		{"bg": "#1D2021", "bg2": "#32302F", "sel": "#504945", "border": "#665C54", "text": "#EBDBB2", "muted": "#B4A795", "accent": "#FE8827",
			"red": "#FD8577", "orange": "#FE8827", "yellow": "#FABD2F", "green": "#B8BB26", "cyan": "#8EC07C", "blue": "#8FAEA2", "purple": "#D895A7", "magenta": "#D895A7"},
	},
	"kanagawa": {
		{"bg": "#DCD5AC", "bg2": "#F2ECBC", "sel": "#D5CEA3", "border": "#B9B28C", "text": "#545464", "muted": "#5D5A50", "accent": "#8B4A00",
			"red": "#A03342", "orange": "#824D00", "yellow": "#785200", "green": "#4E6037", "cyan": "#446058", "blue": "#425A85", "purple": "#624C83", "magenta": "#88455C"},
		{"bg": "#16161D", "bg2": "#2A2A37", "sel": "#363646", "border": "#54546D", "text": "#DCD7BA", "muted": "#A49DB7", "accent": "#FFA066",
			"red": "#E9838F", "orange": "#FFA066", "yellow": "#E6C384", "green": "#98BB6C", "cyan": "#7DAAA1", "blue": "#83A0DA", "purple": "#AA99C6", "magenta": "#D68BA3"},
	},
	"rosepine": {
		{"bg": "#DFDAD9", "bg2": "#FAF4ED", "sel": "#CECACD", "border": "#BDB8BE", "text": "#464261", "muted": "#5E5B73", "accent": "#85514E",
			"red": "#894B5D", "orange": "#85514E", "yellow": "#7E551C", "green": "#4C6460", "cyan": "#3A656C", "blue": "#26657E", "purple": "#68587A", "magenta": "#78516C"},
		{"bg": "#191724", "bg2": "#26233A", "sel": "#403D52", "border": "#524F67", "text": "#E0DEF4", "muted": "#9B98B2", "accent": "#EBBCBA",
			"red": "#EC7596", "orange": "#EBBCBA", "yellow": "#F6C177", "green": "#95B1AC", "cyan": "#9CCFD8", "blue": "#77A3B5", "purple": "#C4A7E7", "magenta": "#D88BBD"},
	},
	"tokyonight": {
		{"bg": "#D0D5E3", "bg2": "#E1E2E7", "sel": "#C4C8DA", "border": "#A8AECB", "text": "#343B58", "muted": "#565A6E", "accent": "#8E4A00",
			"red": "#A23737", "orange": "#8E4A00", "yellow": "#705632", "green": "#4A6230", "cyan": "#006385", "blue": "#215AA8", "purple": "#6E41AE", "magenta": "#B50057"},
		{"bg": "#16161E", "bg2": "#24283B", "sel": "#3B4261", "border": "#545C7E", "text": "#C0CAF5", "muted": "#A9B1D6", "accent": "#FF9E64",
			"red": "#F7768E", "orange": "#FF9E64", "yellow": "#E0AF68", "green": "#9ECE6A", "cyan": "#7DCFFF", "blue": "#7AA2F7", "purple": "#BB9AF7", "magenta": "#FF6BB3"},
	},
	"github": {
		{"bg": "#E6EAEF", "bg2": "#F6F8FA", "sel": "#D1D9E0", "border": "#C8D1DA", "text": "#1F2328", "muted": "#59636E", "accent": "#B43681",
			"red": "#C9232D", "orange": "#A94A0B", "yellow": "#8E5F00", "green": "#187734", "cyan": "#117373", "blue": "#0965D1", "purple": "#7A4BD2", "magenta": "#BE287A"},
		{"bg": "#0D1117", "bg2": "#212830", "sel": "#2A313C", "border": "#3D444D", "text": "#F0F6FC", "muted": "#959CA5", "accent": "#E079B1",
			"red": "#F96F68", "orange": "#ED8326", "yellow": "#D29922", "green": "#3FB950", "cyan": "#1CB0AB", "blue": "#539CF9", "purple": "#B085F8", "magenta": "#E077AF"},
	},
	"paper": {
		{"bg": "#E9E9EC", "bg2": "#F4F4F5", "sel": "#D9D9DE", "border": "#C9C9CF", "text": "#18181B", "muted": "#56565F", "accent": "#6D28D9",
			"red": "#B91C1C", "orange": "#B24309", "yellow": "#7C4A03", "green": "#166534", "cyan": "#0A736A", "blue": "#1D4ED8", "purple": "#7E22CE", "magenta": "#C12269"},
		{"bg": "#18181B", "bg2": "#27272A", "sel": "#3F3F46", "border": "#52525B", "text": "#F4F4F5", "muted": "#A1A1AA", "accent": "#A78BFA",
			"red": "#F87474", "orange": "#FB923C", "yellow": "#FACC15", "green": "#4ADE80", "cyan": "#2DD4BF", "blue": "#60A5FA", "purple": "#C084FC", "magenta": "#F472B6"},
	},
	"solar": {
		{"bg": "#E9E2CD", "bg2": "#F5EFDF", "sel": "#DAD2B9", "border": "#C8BF9F", "text": "#073642", "muted": "#4A5F66", "accent": "#9A370D",
			"red": "#B32420", "orange": "#AF4013", "yellow": "#6B5100", "green": "#4F5C00", "cyan": "#1D6D67", "blue": "#1A5C8A", "purple": "#5257A8", "magenta": "#B12D6D"},
		{"bg": "#002B36", "bg2": "#073642", "sel": "#0B4A5A", "border": "#2E5A66", "text": "#EEE8D5", "muted": "#9CA9A9", "accent": "#F28B5B",
			"red": "#F78F89", "orange": "#E09373", "yellow": "#D3A625", "green": "#A3B51F", "cyan": "#55B4AD", "blue": "#5FB0E6", "purple": "#A9ADEA", "magenta": "#E58AB6"},
	},
	"contrast": {
		{"bg": "#E2E2E2", "bg2": "#F0F0F0", "sel": "#CDCDCD", "border": "#767676", "text": "#000000", "muted": "#3D3D3D", "accent": "#A3201A",
			"red": "#A81C1C", "orange": "#B23A00", "yellow": "#624700", "green": "#1E5E00", "cyan": "#007069", "blue": "#0040A8", "purple": "#6A1B9A", "magenta": "#C00070"},
		{"bg": "#000000", "bg2": "#121212", "sel": "#2A2A2A", "border": "#8A8A8A", "text": "#FFFFFF", "muted": "#D0D0D0", "accent": "#FF8A65",
			"red": "#FF7B72", "orange": "#FF9A4D", "yellow": "#FFD54F", "green": "#7EE787", "cyan": "#4FE0D0", "blue": "#8AB4FF", "purple": "#D2A8FF", "magenta": "#FF8AC4"},
	},
}

// worktreeFills holds each preset's worktree colors, light, then dark: the
// base worktree's, then those of worktreeHues, shades of the theme's hues
// picked to differ from each other, for a color-blind eye too, and from the
// state colors. wall's are drawn by hand: fill/ink/soft/soft ink.
var worktreeFills = map[string][2]string{
	"wall": {
		"#4A4657/#FFFFFF/#DCD9E6/#3A3646 #CF1475/#FFFFFF/#FBDCEC/#8C0A4C #5B4BE1/#FFFFFF/#E2DEFC/#3A2CB0 #FFC914/#23212B/#FFF0B8/#5E4700 #007A72/#FFFFFF/#CDEEEA/#00524D #C24400/#FFFFFF/#FFDCC7/#7A2C00 #1767B3/#FFFFFF/#D3E7FA/#0C4478 #3C7A1F/#FFFFFF/#DCEFCF/#2A5614 #8A2F9E/#FFFFFF/#F1DAF6/#651F76 #7B4A21/#FFFFFF/#EEDDCC/#573212 #22356F/#FFFFFF/#D5DAEC/#1A2957 #666A00/#FFFFFF/#EAEBC0/#474A00 #B3152F/#FFFFFF/#FAD7DA/#7D0D1F",
		"#5A5570/#FFFFFF/#35323F/#C9C4D8 #B01064/#FFFFFF/#451030/#FFC2DF #5546D8/#FFFFFF/#2C2760/#C9C2FF #E6B40C/#23212B/#3F3408/#FFDF7A #00756D/#FFFFFF/#0D3A37/#8FE0D8 #B03E00/#FFFFFF/#432819/#FFBD99 #1560A6/#FFFFFF/#1A3249/#A9D3F7 #37701C/#FFFFFF/#22381A/#B5E09B #80299A/#FFFFFF/#3A1C43/#E9B8F5 #70421C/#FFFFFF/#35230F/#E0B98F #35498C/#FFFFFF/#1B2340/#AEBBE8 #5C6000/#FFFFFF/#2D2F0A/#D3D77F #A3132B/#FFFFFF/#431218/#FFB3BA",
	},
	"flexoki": {
		"#2B2A29 #A02F6F #4F3685 #D0A215 #24837B #BC5215 #3171B2 #768D21 #5E409D #9D4310 #205EA6 #8E6B01 #C03E35",
		"#6A6964 #CE5D97 #C4B9E0 #DFB431 #3AA99F #DA702C #66A0C8 #A0AF54 #8B7EC8 #BC5215 #3171B2 #AD8301 #D14D41",
	},
	"catppuccin": {
		"#6E7186 #CE68B3 #672BB6 #E39C38 #179299 #EA5C0A #3072F6 #40A02B #8337E5 #983C07 #1956CE #623E0D #D62249",
		"#686B81 #F6C7E9 #AB8BCF #FCF1D9 #88D0C4 #FAB387 #84ADF0 #C2ECBF #D1B1F8 #966B51 #6382B4 #9F9170 #D67A94",
	},
	"gruvbox": {
		"#757062 #B4688B #7E3763 #D79921 #689D6A #D96A21 #458588 #8C8B18 #984E7C #9A430A #376A6D #926816 #D23E38",
		"#D5C6A2 #E1ADBB #CA94AD #FBCF69 #8EC07C #FE8A2B #83A598 #C9CB5A #BA7595 #C16113 #6E8B80 #B48822 #FB5F4C",
	},
	"kanagawa": {
		"#67666F #B96884 #8877A1 #DF9C0A #53756B #CD7900 #4D699B #758E55 #5E497E #673D00 #314363 #976700 #C03D50",
		"#787671 #DD9DB1 #CCC2DD #EDD4A6 #75A199 #FFA066 #98B0E0 #ADC989 #A28EC1 #AD6D45 #6A83B5 #AF9464 #D2606D",
	},
	"rosepine": {
		"#757085 #885C7B #9D8AB3 #EA9D34 #56949F #C67874 #235C73 #607E79 #8A75A2 #704442 #1B4759 #966421 #B4637A",
		"#706E84 #CF85B5 #C4A7E7 #E2B26D #9CCFD8 #EBBCBA #5A90A5 #839C97 #D5C0EE #967877 #397A93 #B18B56 #F092AC",
	},
	"tokyonight": {
		"#686D83 #CA0061 #885DC5 #C99E44 #0A779B #BA701F #2E7DE9 #738B59 #6E41AE #874600 #1D5095 #876929 #F5336B",
		"#8B93B6 #FF007C #A586DB #E7C28C #7DCFFF #FF9E64 #7AA2F7 #C1E0A0 #8468B5 #AD6B44 #6282C6 #B38C53 #F991A5",
	},
	"github": {
		"#393D41 #CE2C85 #7943CF #C39A29 #209F9F #E2630E #147ADE #2A8E3E #9761ED #96420A #005CB8 #584100 #E21F36",
		"#D7DDE4 #D25D9C #825FBC #DEAB47 #25B3AE #EE882F #69A9F9 #65C773 #AB7DF8 #B4641D #3C81DA #C2850C #E44B43",
	},
	"paper": {
		"#323235 #DC307C #5E2CB4 #E1AC08 #0C8E83 #EC651F #3F76ED #16A34A #7C3AED #9F3C08 #2157CF #8C6B05 #DC2626",
		"#DBDBDD #F472B6 #C0ABFB #E6BC13 #2DD4BF #FB9644 #60A5FA #75E69E #9A80E6 #BF6F2E #4D84C8 #B4930F #F98D8D",
	},
	"solar": {
		"#244C55 #CB347D #45487D #C4A133 #289B92 #D7764E #2F90D4 #859900 #6C71C4 #9A3911 #1B6497 #916E00 #DD3A37",
		"#D2D3C3 #D53E87 #898DD0 #D3B866 #33A59C #D7764E #5AA7DD #94A51F #787CC9 #CF5929 #268BD2 #B58900 #E04B48",
	},
	"contrast": {
		"#1D1D1D #C30A76 #511575 #E0A800 #00756D #8E2E00 #296CD8 #308514 #70249E #642000 #004DC8 #7D5E00 #CD4646",
		"#636363 #FF8AC4 #C599FF #EBC449 #5DE2D4 #FF9A4D #98BDFF #74D57C #A97FE0 #B86F37 #6382B8 #AD9136 #FF6157",
	},
}
