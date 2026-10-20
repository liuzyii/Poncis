package iam

type RoleTemplate struct {
	Code        string
	Name        string
	Level       int
	Permissions []string
}

// RoleTemplates provides application defaults, independent of persistence. Every call builds new
// slices, including copies of the shared permission lists, so no caller can change the defaults
// another caller receives.
func RoleTemplates(kind string) []RoleTemplate {
	var permissions []string
	adminLevel := 400
	switch kind {
	case "team":
		permissions = teamPermissions
	case "project":
		permissions, adminLevel = projectPermissions, ProjectAdminLevel
	default:
		return []RoleTemplate{}
	}
	return []RoleTemplate{
		{Code: "reader", Name: "读者", Level: 100, Permissions: []string{ReadProject, ReadPage}},
		{Code: "picture_editor", Name: "嵌字", Level: 200, Permissions: []string{ReadProject, ReadPage, EditSource, Export}},
		{Code: "translator", Name: "翻译", Level: 200, Permissions: []string{ReadProject, ReadPage, EditSource, EditTranslation, EditCommentOwn, Prefill, Export}},
		{Code: "proofreader", Name: "校对", Level: 200, Permissions: []string{ReadProject, ReadPage, EditSource, EditTranslation, Select, Prefill, Export, EditCommentOwn, EditCommentOthers}},
		{Code: "admin", Name: "管理员", Level: adminLevel, Permissions: append([]string{}, permissions...)},
		{Code: "creator", Name: "创建者", Level: 500, Permissions: append([]string{}, permissions...)},
	}
}
