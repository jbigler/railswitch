package dashconf

// presets holds every preset's light and dark colours. bg is the ground the
// page's cards lie on (app.css, --card), so in light it is darker than bg2 (D319).
var presets = map[string][2]map[string]string{
	"wall": {
		{"bg": "#EAE8EF", "bg2": "#F3F1F7", "sel": "#DCD9E6", "border": "#C9C5D4", "text": "#23212B", "muted": "#575266",
			"accent": "#A30D5B", "blue": "#4A3AC9", "green": "#1D6B3C", "yellow": "#7A4D00", "purple": "#5B3FD0", "red": "#A3131B"},
		{"bg": "#17161C", "bg2": "#25232E", "sel": "#35323F", "border": "#45414F", "text": "#EFEDF5", "muted": "#B4AFC4",
			"accent": "#FF9CCB", "blue": "#B9B0FF", "green": "#7FD49B", "yellow": "#FFD35C", "purple": "#C9A8FF", "red": "#FF918B"},
	},
	"flexoki": {
		{"bg": "#E6E4D9", "bg2": "#F2F0E5", "sel": "#D6D4C8", "border": "#C4C2B6", "text": "#100F0F", "muted": "#575653",
			"accent": "#9D4310", "blue": "#205EA6", "green": "#4C6006", "yellow": "#6E5300", "purple": "#5E409D", "red": "#A02B24"},
		{"bg": "#100F0F", "bg2": "#1C1B1A", "sel": "#282726", "border": "#403E3C", "text": "#CECDC3", "muted": "#878580",
			"accent": "#DA702C", "blue": "#5B9BD1", "green": "#879A39", "yellow": "#D0A215", "purple": "#8B7EC8", "red": "#E57A6E"},
	},
	"paper": {
		{"bg": "#E9E9EC", "bg2": "#F4F4F5", "sel": "#D9D9DE", "border": "#C9C9CF", "text": "#18181B", "muted": "#56565F",
			"accent": "#6D28D9", "blue": "#1D4ED8", "green": "#166534", "yellow": "#7C4A03", "purple": "#7E22CE", "red": "#B91C1C"},
		{"bg": "#18181B", "bg2": "#27272A", "sel": "#3F3F46", "border": "#52525B", "text": "#F4F4F5", "muted": "#A1A1AA",
			"accent": "#A78BFA", "blue": "#60A5FA", "green": "#4ADE80", "yellow": "#FACC15", "purple": "#C084FC", "red": "#F87171"},
	},
	"solar": {
		{"bg": "#E9E2CD", "bg2": "#F5EFDF", "sel": "#DAD2B9", "border": "#C8BF9F", "text": "#073642", "muted": "#4A5F66",
			"accent": "#9A370D", "blue": "#1A5C8A", "green": "#4F5C00", "yellow": "#6B5100", "purple": "#5257A8", "red": "#B32420"},
		{"bg": "#002B36", "bg2": "#073642", "sel": "#0B4A5A", "border": "#2E5A66", "text": "#EEE8D5", "muted": "#93A1A1",
			"accent": "#F28B5B", "blue": "#5FB0E6", "green": "#A3B51F", "yellow": "#D3A625", "purple": "#A9ADEA", "red": "#F78F89"},
	},
	"contrast": {
		{"bg": "#E2E2E2", "bg2": "#F0F0F0", "sel": "#CDCDCD", "border": "#767676", "text": "#000000", "muted": "#3D3D3D",
			"accent": "#A3201A", "blue": "#0040A8", "green": "#1E5E00", "yellow": "#624700", "purple": "#6A1B9A", "red": "#A81C1C"},
		{"bg": "#000000", "bg2": "#121212", "sel": "#2A2A2A", "border": "#8A8A8A", "text": "#FFFFFF", "muted": "#D0D0D0",
			"accent": "#FF8A65", "blue": "#8AB4FF", "green": "#7EE787", "yellow": "#FFD54F", "purple": "#D2A8FF", "red": "#FF7B72"},
	},
	"catppuccin": {
		{"bg": "#DCE0E8", "bg2": "#E6E9EF", "sel": "#CCD0DA", "border": "#BCC0CC", "text": "#4C4F69", "muted": "#5C5F77",
			"accent": "#A84207", "blue": "#1A58D3", "green": "#2D701E", "yellow": "#8A5812", "purple": "#7D34DC", "red": "#C10E34"},
		{"bg": "#11111B", "bg2": "#1E1E2E", "sel": "#313244", "border": "#45475A", "text": "#CDD6F4", "muted": "#A6ADC8",
			"accent": "#FAB387", "blue": "#89B4FA", "green": "#A6E3A1", "yellow": "#F9E2AF", "purple": "#CBA6F7", "red": "#F38BA8"},
	},
	"gruvbox": {
		{"bg": "#EBDBB2", "bg2": "#FBF1C7", "sel": "#D5C4A1", "border": "#BDAE93", "text": "#3C3836", "muted": "#665C54",
			"accent": "#AC3903", "blue": "#076678", "green": "#66610C", "yellow": "#82550E", "purple": "#8F3F71", "red": "#9D0006"},
		{"bg": "#1D2021", "bg2": "#32302F", "sel": "#504945", "border": "#665C54", "text": "#EBDBB2", "muted": "#A89984",
			"accent": "#FE8019", "blue": "#83A598", "green": "#B8BB26", "yellow": "#FABD2F", "purple": "#D3869B", "red": "#FC6A59"},
	},
	"tokyonight": {
		{"bg": "#D0D5E3", "bg2": "#E1E2E7", "sel": "#B7C1E3", "border": "#A8AECB", "text": "#3256AC", "muted": "#4C5989",
			"accent": "#8E4A00", "blue": "#215AA8", "green": "#4A6230", "yellow": "#705632", "purple": "#6E41AE", "red": "#A23737"},
		{"bg": "#16161E", "bg2": "#24283B", "sel": "#3B4261", "border": "#545C7E", "text": "#C0CAF5", "muted": "#A9B1D6",
			"accent": "#FF9E64", "blue": "#7AA2F7", "green": "#9ECE6A", "yellow": "#E0AF68", "purple": "#BB9AF7", "red": "#F7768E"},
	},
	"github": {
		{"bg": "#E6EAEF", "bg2": "#F6F8FA", "sel": "#D1D9E0", "border": "#C8D1DA", "text": "#1F2328", "muted": "#59636E",
			"accent": "#B43681", "blue": "#0965D1", "green": "#187734", "yellow": "#8E5F00", "purple": "#7A4BD2", "red": "#C9232D"},
		{"bg": "#0D1117", "bg2": "#212830", "sel": "#2A313C", "border": "#3D444D", "text": "#F0F6FC", "muted": "#9198A1",
			"accent": "#DC67A6", "blue": "#4493F8", "green": "#3FB950", "yellow": "#D29922", "purple": "#AB7DF8", "red": "#F85850"},
	},
}

// worktreeFills holds the worktrees' colours of each preset but wall, whose
// own are in app.css: light, then dark; the base worktree's, then w1 to w12.
// A place keeps about its hue in every preset (D332): pink, indigo, yellow,
// teal, orange, blue, green, purple, brown, navy, olive, red.
var worktreeFills = map[string][2]string{
	"flexoki": {
		"#575653 #A02F6F #8B7EC8 #D0A215 #24837B #BC5215 #205EA6 #66800B #5E409D #71320D #163B66 #3D4C07 #AF3029",
		"#6F6E69 #CE5D97 #A699D0 #D0A215 #3AA99F #DA702C #4385BE #879A39 #735EB5 #9D4310 #1A4F8C #536907 #D14D41",
	},
	"paper": {
		"#52525B #DB2777 #4F46E5 #EAB308 #0D9488 #EA580C #2563EB #16A34A #9333EA #92400E #1E3A8A #4D7C0F #DC2626",
		"#52525B #DB2777 #4F46E5 #EAB308 #0D9488 #EA580C #2563EB #16A34A #9333EA #92400E #1E3A8A #4D7C0F #DC2626",
	},
	"solar": {
		"#586E75 #D33682 #6C71C4 #B58900 #2AA198 #CB4B16 #268BD2 #859900 #9A3F96 #7D2F0F #14507A #4F5C00 #DC322F",
		"#586E75 #D33682 #6C71C4 #B58900 #2AA198 #CB4B16 #268BD2 #859900 #9A3F96 #7D2F0F #14507A #4F5C00 #DC322F",
	},
	"contrast": {
		"#3D3D3D #A8005C #3F2FC9 #FFC400 #006B63 #B23A00 #0040A8 #1E5E00 #6A1B9A #5C3210 #14235C #4A4D00 #A81C1C",
		"#B0B0B0 #FF8AC4 #A79BFF #FFD54F #4FE0D0 #FF8A65 #8AB4FF #7EE787 #D2A8FF #D9A066 #5C7CFA #C6CC3A #FF5A50",
	},
	"catppuccin": {
		"#6C6F85 #EA76CB #7287FD #DF8E1D #179299 #FE640B #1E66F5 #40A02B #8839EF #DD7878 #209FB5 #04A5E5 #D20F39",
		"#585B70 #F5C2E7 #B4BEFE #F9E2AF #94E2D5 #FAB387 #89B4FA #A6E3A1 #CBA6F7 #F2CDCD #74C7EC #89DCEB #F38BA8",
	},
	"gruvbox": {
		"#665C54 #B16286 #458588 #D79921 #427B58 #D65D0E #076678 #98971A #8F3F71 #AF3A03 #689D6A #79740E #CC241D",
		"#7C6F64 #D3869B #83A598 #FABD2F #8EC07C #FE8019 #458588 #B8BB26 #B16286 #D65D0E #689D6A #98971A #FB4934",
	},
	"tokyonight": {
		"#68709A #D20065 #7890DD #8C6C3E #118C74 #B15C00 #2E7DE9 #587539 #9854F1 #C64343 #007197 #387068 #F52A65",
		"#737AA2 #FF007C #3D59A1 #E0AF68 #1ABC9C #FF9E64 #7AA2F7 #9ECE6A #BB9AF7 #DB4B4B #7DCFFF #41A6B5 #F7768E",
	},
	"github": {
		"#647182 #CE2C85 #5A61E7 #B88700 #179B9B #EB670F #006EDB #2C8141 #A830E8 #856D4C #007B94 #64762D #DF0C24",
		"#576270 #D34591 #514ED4 #D3910D #1CB0AB #ED8326 #0576FF #2F6F37 #B643EF #94774C #036A8C #7A8321 #EB3342",
	},
}
