# Live smoke test for the GoTail admin SPA + JSON API against a running demo
# server (default http://127.0.0.1:8080; override with $env:GOTAIL_VERIFY_BASE).
# Credentials default to the demo's seeded superuser; override with
# $env:GOTAIL_VERIFY_EMAIL / $env:GOTAIL_VERIFY_PASSWORD.
$ErrorActionPreference = "Stop"
$base = if ($env:GOTAIL_VERIFY_BASE) { $env:GOTAIL_VERIFY_BASE } else { "http://127.0.0.1:8080" }
$email = if ($env:GOTAIL_VERIFY_EMAIL) { $env:GOTAIL_VERIFY_EMAIL } else { "admin@example.com" }
$password = if ($env:GOTAIL_VERIFY_PASSWORD) { $env:GOTAIL_VERIFY_PASSWORD } else { "secret123" }
$jar = Join-Path $env:TEMP "gotail-verify-cookies.txt"
if (Test-Path $jar) { Remove-Item $jar }
$fail = 0

function Check($name, $cond) {
    if ($cond) { Write-Host "PASS  $name" } else { Write-Host "FAIL  $name"; $script:fail++ }
}

# GET a URL; returns [Code, Body]. The trailing %{http_code} line is separated
# from the body.
function Get-Page($url, $useJar) {
    $args = @("-s", "-w", "`n%{http_code}")
    if ($useJar) { $args += @("-b", $jar) }
    $raw = (& curl.exe @args $url) -join "`n"
    $lines = ($raw -replace "`r", "") -split "`n"
    return [pscustomobject]@{ Code = $lines[-1]; Body = ($lines[0..($lines.Count - 2)] -join "`n") }
}

# GET a JSON API endpoint and parse the body.
function Get-Json($url, $useJar) {
    $p = Get-Page $url $useJar
    if ($p.Body -eq "") { return [pscustomobject]@{ Code = $p.Code; Json = $null } }
    try { return [pscustomobject]@{ Code = $p.Code; Json = ($p.Body | ConvertFrom-Json) } }
    catch { return [pscustomobject]@{ Code = $p.Code; Json = $null } }
}

# --- SPA shell: /admin and client-side routes fall back to index.html ---
$p = Get-Page "$base/admin" $false
Check "SPA /admin 200" ($p.Code -eq "200")
Check "SPA has #root div" ($p.Body -match '<div id="root">')

$p = Get-Page "$base/admin/pages" $false
Check "SPA client route /admin/pages falls back to index.html" ($p.Code -eq "200" -and $p.Body -match '<div id="root">')

# --- assets are served under the build id and cached immutably ---
# File names on disk are stable (no content hash: the committed bundle is
# embedded, and a hash per build would churn the repository — see vite.config.ts),
# so the *URL* carries a digest of the bundle instead: index.html is no-cache and
# points at …/assets/<id>/…, which the browser may keep forever. A URL without the
# id is answered too — an open tab from before a deploy — but only revalidated.
$p = Get-Page "$base/admin" $false
if (-not ($p.Body -match 'src="(/admin/assets/([0-9a-f]+)/index\.js)"')) { throw "no versioned JS asset reference in index.html" }
$jsAsset = $Matches[1]
$buildID = $Matches[2]
$raw = (& curl.exe -s -o NUL -w "%{http_code} %{content_type}" $base$jsAsset) -join " "
Check "JS asset 200 + text/javascript" ($raw -match "^200 text/javascript")

if (-not ($p.Body -match 'href="(/admin/assets/[0-9a-f]+/index\.css)"')) { throw "no versioned CSS asset reference in index.html" }
$cssAsset = $Matches[1]
$raw = (& curl.exe -s -o NUL -w "%{http_code} %{content_type}" $base$cssAsset) -join " "
Check "CSS asset 200 + text/css" ($raw -match "^200 text/css")

$headers = (& curl.exe -s -D - -o NUL $base$jsAsset) -join "`n"
Check "versioned JS asset is immutable" ($headers -match "(?im)^cache-control:\s*public, max-age=\d+, immutable")

$headers = (& curl.exe -s -D - -o NUL "$base/admin/assets/index.js") -join "`n"
Check "unversioned JS asset is revalidated" ($headers -match "(?im)^cache-control:\s*no-cache")
Check "unversioned JS asset carries an ETag" ($headers -match "(?im)^etag:")

# A deferred asset is embedded too: the date/number controls are fetched the
# first time a screen renders one (see lazy-controls.tsx). It is resolved
# relative to the entry, so it inherits the same build id.
$controls = Join-Path $PSScriptRoot "dist/assets/shared-controls.js"
if (Test-Path $controls) {
    $raw = (& curl.exe -s -o NUL -w "%{http_code} %{content_type}" "$base/admin/assets/$buildID/shared-controls.js") -join " "
    Check "deferred controls 200 + text/javascript" ($raw -match "^200 text/javascript")
}

# --- unauthenticated API gets JSON 401 (no redirect) ---
$p = Get-Json "$base/admin/api/me" $false
Check "unauth /admin/api/me is 401" ($p.Code -eq "401")
Check "unauth body has error field" ($null -ne $p.Json -and $p.Json.PSObject.Properties["error"] -ne $null)

# --- authenticate via JSON login (file payload: avoids shell quoting issues) ---
$loginFile = Join-Path $env:TEMP "gotail-verify-login.json"
Set-Content -Path $loginFile -Value (@{ email = $email; password = $password } | ConvertTo-Json -Compress) -Encoding ascii
$out = (& curl.exe -s -c $jar -o NUL -w "%{http_code}" "$base/admin/api/login" -H "Content-Type: application/json" --data "@$loginFile")
Check "login post 200" ($out -eq "200")

$p = Get-Json "$base/admin/api/me" $true
Check "me returns email" ($p.Code -eq "200" -and $p.Json.user.email -eq $email)
Check "me returns site name" ($p.Code -eq "200" -and $p.Json.site_name -ne "")

# --- dashboard ---
$p = Get-Json "$base/admin/api/dashboard" $true
Check "dashboard 200" ($p.Code -eq "200")
Check "dashboard has snippets table" ($null -ne $p.Json.snippets)

# --- pages list (top level = children of the hidden abstract root) ---
$p = Get-Json "$base/admin/api/pages" $true
Check "pages 200" ($p.Code -eq "200")
$homeRow = $p.Json.rows | Where-Object { $_.title -eq "Home" }
Check "pages has Home row" ($null -ne $homeRow)
if ($null -eq $homeRow) { throw "Home row not found in pages list" }
$homeID = [string]$homeRow.id

# --- page new form: parent select offers the hidden root, no root type option ---
$p = Get-Json "$base/admin/api/pages/new" $true
Check "new form 200" ($p.Code -eq "200")
$parentField = $p.Json.fields | Where-Object { $_.name -eq "parent" }
Check "new form has parent field" ($null -ne $parentField)
if (-not ($parentField.options | Where-Object { $_.label -eq "Root" })) { throw "root option missing in new form" }
$rootID = [string]($parentField.options | Where-Object { $_.label -eq "Root" }).value
$typeField = $p.Json.fields | Where-Object { $_.name -eq "content_type" }
Check "new form hides root type" (-not ($typeField.options | Where-Object { $_.value -eq "root.RootPage" }))

# --- hidden root is not addressable from page routes ---
$p = Get-Json "$base/admin/api/pages/$rootID" $true
Check "root edit 404" ($p.Code -eq "404")

# --- page edit form (homepage) ---
$p = Get-Json "$base/admin/api/pages/$homeID" $true
Check "edit 200" ($p.Code -eq "200")
Check "edit page is live" ($p.Json.page.live -eq $true)
Check "edit has breadcrumbs" (@($p.Json.page.breadcrumbs).Count -ge 1)
Check "edit form has body field" (($p.Json.fields | Where-Object { $_.name -eq "body" }) -ne $null)

# --- media / users / settings / sites ---
$p = Get-Json "$base/admin/api/media" $true
Check "media list 200" ($p.Code -eq "200")

$p = Get-Json "$base/admin/api/users" $true
Check "users list 200" ($p.Code -eq "200")
Check "users has admin row" (($p.Json.users | Where-Object { $_.email -eq $email }) -ne $null)

$p = Get-Json "$base/admin/api/settings" $true
Check "settings 200 with locales" ($p.Code -eq "200" -and @($p.Json.locales).Count -ge 1)

$p = Get-Json "$base/admin/api/sites" $true
Check "sites list 200" ($p.Code -eq "200")
Check "sites has default site" (($p.Json.sites | Where-Object { $_.is_default_site }) -ne $null)

# --- StreamField block editor: article with a stream body ---
$p = Get-Json "$base/admin/api/pages?flat=true" $true
Check "flat pages 200" ($p.Code -eq "200")
$article = $p.Json.rows | Where-Object { $_.title -like "*StreamField*" }
if ($null -eq $article) { throw "StreamField article not found in demo data" }
$articleID = [string]$article.id

$p = Get-Json "$base/admin/api/pages/$articleID" $true
Check "article edit 200" ($p.Code -eq "200")
$bodyField = $p.Json.fields | Where-Object { $_.name -eq "body" }
Check "article body is stream field" ($null -ne $bodyField -and $bodyField.kind -eq "stream")
$allowedTypes = @($bodyField.allowed_blocks | ForEach-Object { $_.type })
Check "stream field advertises allowed blocks" (($allowedTypes -contains "rich_text") -and ($allowedTypes -contains "block_quote"))

# Save an edited stream (reordered + one block), exactly as the SPA submits it.
# The demo article model carries every field kind, so the payload submits the
# full form (numbers/checkboxes as strings).
$slug = $article.url.TrimStart("/")
$stream = '{"items":[{"type":"block_quote","value":{"content":"Smoke quote","citation":"Verify"}},{"type":"rich_text","value":{"html":"<p>Smoke <b>bold</b> text</p>"}}]}'
$extra = @{ subtitle = "Structured content with StreamField"; author = "The gotail demo"; summary = "Demo summary text"; hero_image = "2"; attachment = "0"; featured_author = "1"; rating = "5"; featured = "1"; scheduled_at = "2026-03-14T09:00:00" }
$putFile = Join-Path $env:TEMP "gotail-verify-stream.json"
Set-Content -Path $putFile -Value (@{ title = $article.title; slug = $slug; body = $stream } + $extra | ConvertTo-Json -Compress) -Encoding ascii
$out = (& curl.exe -s -b $jar -o NUL -w "%{http_code}" "$base/admin/api/pages/$articleID" -X PUT -H "Content-Type: application/json" --data "@$putFile")
Check "stream edit save 200" ($out -eq "200")
$out = (& curl.exe -s -b $jar -o NUL -w "%{http_code}" "$base/admin/api/pages/$articleID/publish" -X POST)
Check "article publish 200" ($out -eq "200")

# --- dashboard revision feed: page title + created_at, no content_type/comment ---
$p = Get-Json "$base/admin/api/dashboard" $true
$dashRev = @($p.Json.revisions)[0]
Check "dashboard revisions show page title" ($null -ne $dashRev -and $dashRev.title -eq $article.title)
Check "dashboard revisions show author + status, no content_type/comment" ($null -ne $dashRev -and $dashRev.PSObject.Properties["created_at"] -ne $null -and $dashRev.created_by -ne "" -and $dashRev.status -eq "published" -and $dashRev.PSObject.Properties["content_type"] -eq $null -and $dashRev.PSObject.Properties["comment"] -eq $null)

$p = Get-Page "$base$($article.url)" $false
$iQuote = $p.Body.IndexOf("Smoke quote"); $iText = $p.Body.IndexOf("bold")
Check "public shows edited stream in saved order" ($iQuote -ge 0 -and $iText -ge 0 -and $iQuote -lt $iText)
Check "public keeps bold markup" ($p.Body -match 'Smoke <b>bold</b> text')

# Validation: an unknown block type must be rejected (the demo schema allows
# every built-in type, so use one that does not exist).
$badStream = '{"items":[{"type":"no_such_block","value":{"value":"x"}}]}'
Set-Content -Path $putFile -Value (@{ title = $article.title; slug = $slug; body = $badStream } | ConvertTo-Json -Compress) -Encoding ascii
$out = (& curl.exe -s -b $jar -w "`n%{http_code}" "$base/admin/api/pages/$articleID" -X PUT -H "Content-Type: application/json" --data "@$putFile") -join "`n"
Check "disallowed block type rejected 400" (($out -split "`n")[-1] -eq "400")

# --- logout ---
$out = (& curl.exe -s -b $jar -o NUL -w "%{http_code}" "$base/admin/api/logout" -X POST)
Check "logout 204" ($out -eq "204")
$p = Get-Json "$base/admin/api/me" $false
Check "post-logout me is 401" ($p.Code -eq "401")

Write-Host ""
if ($fail -eq 0) { Write-Host "ALL CHECKS PASSED" } else { Write-Host "$fail CHECK(S) FAILED" }
exit $fail
