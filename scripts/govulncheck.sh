#!/bin/sh
# Runs govulncheck on the dependencies of the binary and on the code, and
# fails on any finding that .govulncheck-ignore does not list with a reason.
# GOVULNCHECK_VERSION picks the version of govulncheck (default: latest).
set -eu

version=${GOVULNCHECK_VERSION:-latest}
accepted=$(sed -e 's/#.*//' .govulncheck-ignore | awk 'NF { print $1 }')
rc=0

check() {
	# With -format json, govulncheck exits 0 whatever it finds.
	out=$(go run "golang.org/x/vuln/cmd/govulncheck@$version" -format json "$@")
	for id in $(printf '%s\n' "$out" | jq -r 'select(.finding) | .finding.osv' | sort -u); do
		summary=$(printf '%s\n' "$out" | jq -r --arg id "$id" 'select(.osv.id == $id) | .osv.summary')
		if printf '%s\n' "$accepted" | grep -qx "$id"; then
			echo "govulncheck $*: $id accepted (.govulncheck-ignore): $summary"
		else
			echo "govulncheck $*: $id: $summary (https://pkg.go.dev/vuln/$id)"
			rc=1
		fi
	done
}

check -C cmd/sidereal-lxd -scan module
check ./...
exit $rc
