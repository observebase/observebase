package docsite

const URL = "https://docs.observebase.com"

func Page(page string) string {
	return URL + "/" + page
}
