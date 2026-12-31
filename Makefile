# The one local command: what CI's short gate runs (scripts/verify.sh). Each project's CI job
# calls the same script, so local and CI cannot drift. The operator's own Makefile is
# operator/Makefile (make -C operator verify).
#
#   make verify              the projects changed since origin/main, their full short gate
#   make verify-push         the same projects, lint and compile only (what the pre-push hook runs)
#   make verify-all          every project
#   make verify-<project>    one project, for example make verify-operator, verify-dashboard,
#                            verify-indexer (the list is in scripts/verify.sh)
.PHONY: verify verify-changed verify-all verify-push

verify verify-changed:
	scripts/verify.sh

verify-push:
	scripts/verify.sh --push

verify-all:
	scripts/verify.sh all

verify-%:
	scripts/verify.sh $*
