// Package checks lists the checks that ship with RepoDoctor. Adding a check
// means appending it here; nothing else needs to change.
package checks

import (
	"github.com/sssamridhi/repodoctor/internal/check"
	"github.com/sssamridhi/repodoctor/internal/checks/ci"
	"github.com/sssamridhi/repodoctor/internal/checks/docker"
	"github.com/sssamridhi/repodoctor/internal/checks/docs"
	"github.com/sssamridhi/repodoctor/internal/checks/env"
	"github.com/sssamridhi/repodoctor/internal/checks/gitcheck"
	"github.com/sssamridhi/repodoctor/internal/checks/largefiles"
	"github.com/sssamridhi/repodoctor/internal/checks/project"
	"github.com/sssamridhi/repodoctor/internal/checks/remote"
	"github.com/sssamridhi/repodoctor/internal/checks/secrets"
	"github.com/sssamridhi/repodoctor/internal/checks/tests"
	"github.com/sssamridhi/repodoctor/internal/checks/todo"
	"github.com/sssamridhi/repodoctor/internal/checks/vulns"
)

// Default returns every built-in check in report order.
func Default() []check.Check {
	return []check.Check{
		project.New(),
		gitcheck.New(),
		remote.New(),
		docs.New(),
		tests.New(),
		ci.New(),
		docker.New(),
		env.New(),
		secrets.New(),
		vulns.New(),
		largefiles.New(),
		todo.New(),
	}
}
