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
}
