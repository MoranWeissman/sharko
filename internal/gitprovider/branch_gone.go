package gitprovider

import "strings"

// BranchAlreadyGone says whether a DeleteBranch error only means the branch
// is not there any more. That is the wanted end state after a merge, because
// GitHub, Gitea and Azure DevOps can all delete the branch themselves when
// the pull request merges. It is not a failure and must not be logged as one.
func BranchAlreadyGone(err error) bool {
	if err == nil {
		return false
	}
	m := strings.ToLower(err.Error())
	for _, s := range []string{"reference does not exist", "branch not found", "not found", "404", "does not exist", "already deleted"} {
		if strings.Contains(m, s) {
			return true
		}
	}
	return false
}
