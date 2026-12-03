# shellcheck shell=bash
# Sourced by fixture setup.sh files that need a git repository. Commits are made without the user's
# git configuration, so a fixture runs the same anywhere.
git_init() { git init -q -b main "$1" && cd "$1" || exit 1; }
git_commit() { # message
  git add -A
  git -c user.name=fixture -c user.email=fixture@example.invalid -c commit.gpgsign=false commit -q -m "$1"
}
