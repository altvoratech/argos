package lang

import "golang.org/x/sys/windows"

// system is the display language of the account. Git Bash invents a LANG of its own, and the
// answer cannot depend on the terminal that started Argos.
func system() string {
	tags, err := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME)
	if err != nil || len(tags) == 0 {
		return ""
	}
	return tags[0]
}
