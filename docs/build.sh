#!/usr/bin/env bash
# Makes the website in docs/public. usage: bash docs/build.sh HUGO ADDRESS, such as bash docs/build.sh hugo https://gotail.org
#
# At ADDRESS are the docs of the newest release, and at ADDRESS/dev those of the last commit. A commit that changes nothing but
# the docs corrects them, and is in both. What is new comes in one commit with its code, and waits for the next release.
set -euo pipefail
cd "$(dirname "$0")/.."
hugo=$1 address=${2%/} public=$PWD/docs/public released=$(mktemp -d)
release=$(git tag --sort=-version:refname | grep -Ex 'v[0-9]+\.[0-9]+\.[0-9]+' | head -n 1)

git worktree add --quiet --detach "$released" "$release"
trap 'git worktree remove --force "$released"' EXIT
for commit in $(git rev-list --reverse --no-merges "$release..HEAD" -- docs); do
  [ -z "$(git show --pretty= --name-only "$commit" -- ':!docs')" ] || continue
  git -C "$released" -c user.name=docs -c user.email=docs@localhost cherry-pick "$commit" > /dev/null 2>&1 && continue
  git -C "$released" cherry-pick --abort
  echo "::warning::This is not in the docs of $release, because they are different there: $(git log -1 --format='%h %s' "$commit")"
done

export HUGO_PARAMS_RELEASE=$release
"$hugo" --source "$released/docs" --minify --baseURL "$address/" --destination "$public" --cleanDestinationDir
mkdir -p docs/data
(cd "$public" && find . -name index.html) | sed -E 's#^\.#- #; s#index\.html$##' > docs/data/released.yaml
HUGO_PARAMS_DEV=true HUGO_DISABLEKINDS="rss taxonomy term sitemap 404" \
  "$hugo" --source docs --minify --baseURL "$address/dev/" --destination "$public/dev"
