package config

// SaveTrust records in file, a config file of the user's, that the user
// trusts the project whose key is key (ProjectInfo.Trust.Key):
//
//	[projects."<key>"]
//	trust_level = "trusted"
//
// Lesson 18 added this at the end of the file, and could not when the file
// said something of the project already, or held the projects in an
// inline table. Lesson 21 edits the file in place (EditFile): the value
// goes where it belongs, and every other byte stays. Codex records trust
// the same way, from its trust prompt and from codex exec --trust
// (set_project_trust_level, core/src/config/mod.rs).
func SaveTrust(file, key string) error {
	_, err := EditFile(file, Edit{Path: []string{"projects", key, "trust_level"}, Value: "trusted"})
	return err
}
