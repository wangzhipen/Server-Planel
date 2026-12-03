#!/usr/bin/env bash
# enable-main-protection.sh - turn on the main branch gate (docs/ci-gate.md):
# changes reach main only through pull requests whose required checks passed.
# Needs a gh login with admin rights on the repository, and a plan that
# allows rulesets on it (a private repository needs GitHub Pro or Team).
#
#   bash scripts/enable-main-protection.sh [--allow-owner-bypass] [--dry-run] [--repo OWNER/NAME]
#
# Running it again updates the ruleset it made instead of adding another.
set -euo pipefail

REPO=${GH_REPO:-wangzhipen/Server-Planel}
BYPASS=0
DRY=0
while [ $# -gt 0 ]; do
  case "$1" in
    --allow-owner-bypass) BYPASS=1 ;;
    --dry-run) DRY=1 ;;
    --repo) REPO=$2; shift ;;
    *) echo "unknown option: $1" >&2; exit 2 ;;
  esac
  shift
done

NAME="main gate"
# The job names of the required checks (docs/ci-gate.md). 15368 is GitHub
# Actions, so a status of the same name from elsewhere does not count.
CHECKS_JSON='{"context":"go","integration_id":15368},{"context":"desktop","integration_id":15368},{"context":"frontend","integration_id":15368},{"context":"postgres","integration_id":15368},{"context":"drill","integration_id":15368},{"context":"install (ubuntu-22.04)","integration_id":15368},{"context":"install (ubuntu-24.04)","integration_id":15368}'
if [ "$BYPASS" = 1 ]; then
  # 5 is the repository admin role.
  BYPASS_JSON='[{"actor_id":5,"actor_type":"RepositoryRole","bypass_mode":"always"}]'
else
  BYPASS_JSON='[]'
fi

BODY=$(cat <<JSON
{
  "name": "$NAME",
  "target": "branch",
  "enforcement": "active",
  "conditions": {"ref_name": {"include": ["refs/heads/main"], "exclude": []}},
  "bypass_actors": $BYPASS_JSON,
  "rules": [
    {"type": "deletion"},
    {"type": "non_fast_forward"},
    {"type": "pull_request", "parameters": {
      "required_approving_review_count": 0,
      "dismiss_stale_reviews_on_push": false,
      "require_code_owner_review": false,
      "require_last_push_approval": false,
      "required_review_thread_resolution": false,
      "allowed_merge_methods": ["merge", "squash", "rebase"]
    }},
    {"type": "required_status_checks", "parameters": {
      "strict_required_status_checks_policy": false,
      "required_status_checks": [$CHECKS_JSON]
    }}
  ]
}
JSON
)

if [ "$DRY" = 1 ]; then
  printf '%s\n' "$BODY"
  exit 0
fi

existing=$(gh api "repos/$REPO/rulesets" --jq ".[] | select(.name == \"$NAME\") | .id" 2>/dev/null || true)
if [ -n "$existing" ]; then
  printf '%s' "$BODY" | gh api -X PUT "repos/$REPO/rulesets/$existing" --input - --jq '"updated ruleset \(.id): \(.name)"'
else
  printf '%s' "$BODY" | gh api -X POST "repos/$REPO/rulesets" --input - --jq '"created ruleset \(.id): \(.name)"'
fi
# Auto-merge lets a pull request merge itself once the checks pass.
gh api -X PATCH "repos/$REPO" -F allow_auto_merge=true --jq '"auto-merge allowed: \(.allow_auto_merge)"'
