#!/bin/bash
# Puts the key for updates behind a lock at GitHub: only a run for a version tag
# (v*) gets it, and only after you have approved that run on its page. Without
# this, everybody who can change a workflow can read the key.
set -e
key=${1:-$HOME/sovmesh-update-key.txt}; repo=${2:-jehadbaeth/sovmesh}; at=repos/$repo/environments/release
[ -r "$key" ] || { echo "$key is not there. Give the place of your copy: $0 FILE"; exit 1; }
gh auth status > /dev/null || exit 1
me=$(gh api user -q .id)
gh api -X PUT "$at" --input - > /dev/null <<J
{"reviewers": [{"type": "User", "id": $me}], "deployment_branch_policy": {"protected_branches": false, "custom_branch_policies": true}}
J
gh api "$at/deployment-branch-policies" -q '.branch_policies[] | .type + " " + .name' | grep -qx 'tag v\*' ||
  gh api -X POST "$at/deployment-branch-policies" -f name='v*' -f type=tag > /dev/null
head -n 1 "$key" | tr -d '\n' | gh secret set UPDATE_KEY -R "$repo" --env release
# Only now, so that there is always one that works.
if gh secret list -R "$repo" | grep -q '^UPDATE_KEY'; then gh secret delete UPDATE_KEY -R "$repo"; fi
echo "Who has to approve:   $(gh api "$at" -q '[.protection_rules[].reviewers[]?.reviewer.login] | join(", ")')"
echo "Which runs may ask:   $(gh api "$at/deployment-branch-policies" -q '[.branch_policies[] | .type + " " + .name] | join(", ")')"
echo "Keys behind the lock: $(gh secret list -R "$repo" --env release --json name -q '[.[].name] | join(", ")')"
