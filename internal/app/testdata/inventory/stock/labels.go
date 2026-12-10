package stock

var categoryLabels = map[string]string{
	"hw": "Hardware",
	"sw": "Software",
}

// Label returns the display name of a category code, or the code itself when it has none.
func Label(category string) string {
	if label, ok := categoryLabels[category]; ok {
		return label
	}
	return category
}
