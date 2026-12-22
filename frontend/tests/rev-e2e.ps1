$ErrorActionPreference = "Stop"
$base = "http://127.0.0.1:8081"

function DoCurl($url, $method, $cookie, $payloadFile) {
    $args = @("-s")
    if ($method) { $args += "-X"; $args += $method }
    if ($cookie) { $args += "-b"; $args += "gotail_session=$cookie" }
    if ($payloadFile) { $args += "--data"; $args += "@$payloadFile" }
    & curl.exe @args -H "Content-Type: application/json" $url | Out-String
}

# 1. login -> session cookie
$json = '{"email":"admin@example.com","password":"secret123"}'
Set-Content -Path "$env:TEMP\rev-login.json" -Value $json -Encoding ascii
$hdrFile = "$env:TEMP\rev-hdr.txt"
& curl.exe -s -D $hdrFile -X POST "$base/admin/api/login" --data "@$env:TEMP\rev-login.json" -H "Content-Type: application/json" | Out-Null
$line = Get-Content $hdrFile | Where-Object { $_ -match "gotail_session" }
$cookie = ($line -replace "^.*gotail_session=", "") -split ";" | Select-Object -First 1
if (-not $cookie) { Write-Output "FAIL login"; exit 1 }
Write-Output "OK login"

# 2. save draft A (title + 2-block body). The demo article model carries every
# field kind, so the payload submits the full form (numbers/checkboxes as
# strings, exactly as the SPA does).
$extra = @{ subtitle = "Structured content with StreamField"; author = "The gotail demo"; summary = "Demo summary text"; hero_image = "2"; attachment = "0"; featured_author = "1"; rating = "9"; featured = "1"; scheduled_at = "2026-03-14T09:00:00" }
$itemsA = '{"items":[{"type":"rich_text","value":{"html":"<p>Rev A text</p>"}},{"type":"block_quote","value":{"content":"Quote A","citation":"Author A"}}]}'
$payloadA = @{ title = "A StreamField Article"; slug = "streamfield-article"; meta_title = ""; meta_description = ""; body = $itemsA } + $extra | ConvertTo-Json -Compress
Set-Content -Path "$env:TEMP\rev-a.json" -Value $payloadA -Encoding ascii
$out = DoCurl "$base/admin/api/pages/5" "PUT" $cookie "$env:TEMP\rev-a.json"
Write-Output ("save A: " + $out.Trim())

# 3. save draft B (different title, 1-block body)
$itemsB = '{"items":[{"type":"rich_text","value":{"html":"<p>Rev B text</p>"}}]}'
$payloadB = @{ title = "A StreamField Article B"; slug = "streamfield-article"; meta_title = ""; meta_description = ""; body = $itemsB } + $extra | ConvertTo-Json -Compress
Set-Content -Path "$env:TEMP\rev-b.json" -Value $payloadB -Encoding ascii
$out = DoCurl "$base/admin/api/pages/5" "PUT" $cookie "$env:TEMP\rev-b.json"
Write-Output ("save B: " + $out.Trim())

# 4. publish so the latest revision is flagged published
$out = DoCurl "$base/admin/api/pages/5/publish" "POST" $cookie $null
Write-Output ("publish: " + $out.Trim())

# 5. list revisions
$out = DoCurl "$base/admin/api/pages/5/revisions" $null $cookie $null
$revs = $out | ConvertFrom-Json
$rows = @($revs.revisions | Where-Object { $null -ne $_ })
$n = $rows.Count
Write-Output ("revisions count: " + $n)
if ($n -lt 2) { Write-Output "FAIL expected >=2 revisions"; exit 1 }
$newest = $rows[0].id
$older = $rows[1].id
$latestId = $revs.latest_revision_id
Write-Output ("newest=" + $newest + " older=" + $older + " latest_revision_id=" + $latestId)
if ($latestId -ne $newest) { Write-Output "FAIL latest_revision_id mismatch"; exit 1 }
if ($rows[0].status -ne "published") { Write-Output ("FAIL latest status after publish: " + $rows[0].status); exit 1 }

# 6. diff older -> newest
$out = DoCurl "$base/admin/api/pages/5/revisions/diff?from=$older&to=$newest" $null $cookie $null
$diff = $out | ConvertFrom-Json
$fields = @($diff.fields)
$titleChanged = ($fields | Where-Object { $_.field -eq "title" -and $_.status -eq "changed" })
Write-Output ("diff fields: " + $fields.Count)
if (-not $titleChanged) { Write-Output "FAIL title not changed in diff"; exit 1 }

# 7. compare older vs live
$out = DoCurl "$base/admin/api/pages/5/revisions/$older/compare" $null $cookie $null
$cmp = $out | ConvertFrom-Json
Write-Output ("compare has_changes: " + $cmp.has_changes)
if ($cmp.has_changes -ne $true) { Write-Output "FAIL compare expected changes"; exit 1 }

# 8. restore older revision -> its content becomes the draft
$out = DoCurl "$base/admin/api/pages/5/revisions/$older/restore" "POST" $cookie $null
Write-Output ("restore: " + $out.Trim())
$out = DoCurl "$base/admin/api/pages/5" $null $cookie $null
$page = $out | ConvertFrom-Json
$bodyVal = ($page.fields | Where-Object { $_.name -eq "body" }).value
$live = $page.page.live
Write-Output ("after restore: live=" + $live + " bodyHasA=" + ($bodyVal -match "Rev A text") + " title=" + (($page.fields | Where-Object { $_.name -eq "title" }).value))
if ($live -ne $true) { Write-Output "FAIL page not live after restore"; exit 1 }
if ($bodyVal -notmatch "Rev A text") { Write-Output "FAIL restored body missing Rev A text"; exit 1 }

# 9. the restore is the newest entry of the history
$out = DoCurl "$base/admin/api/pages/5/revisions" $null $cookie $null
$revs2 = $out | ConvertFrom-Json
Write-Output ("latest after restore: " + $revs2.latest_revision_id)
if ($revs2.latest_revision_id -ne $revs2.revisions[0].id) { Write-Output "FAIL latest_revision_id is not the restore"; exit 1 }
if ($revs2.revisions[0].status -ne "published + draft") { Write-Output ("FAIL restored revision status: " + $revs2.revisions[0].status); exit 1 }

# 10. saving on a live page stamps the new revision "published + draft"
$payloadC = @{ title = "A StreamField Article"; slug = "streamfield-article"; meta_title = ""; meta_description = ""; body = $itemsA } + $extra | ConvertTo-Json -Compress
Set-Content -Path "$env:TEMP\rev-c.json" -Value $payloadC -Encoding ascii
$out = DoCurl "$base/admin/api/pages/5" "PUT" $cookie "$env:TEMP\rev-c.json"
Write-Output ("save C: " + $out.Trim())
$out = DoCurl "$base/admin/api/pages/5/revisions" $null $cookie $null
$revs3 = $out | ConvertFrom-Json
$rows3 = @($revs3.revisions | Where-Object { $null -ne $_ })
Write-Output ("newest status after save C: " + $rows3[0].status)
if ($rows3[0].status -ne "published + draft") { Write-Output ("FAIL save on live page not published + draft: " + $rows3[0].status); exit 1 }

# 11. unpublish records its own "unpublished" revision
$out = DoCurl "$base/admin/api/pages/5/unpublish" "POST" $cookie $null
Write-Output ("unpublish: " + $out.Trim())
$out = DoCurl "$base/admin/api/pages/5/revisions" $null $cookie $null
$revs4 = $out | ConvertFrom-Json
$rows4 = @($revs4.revisions | Where-Object { $null -ne $_ })
Write-Output ("newest status after unpublish: " + $rows4[0].status)
if ($rows4[0].status -ne "unpublished") { Write-Output ("FAIL unpublish revision not unpublished: " + $rows4[0].status); exit 1 }

# 12. republish so the demo page is left live
$out = DoCurl "$base/admin/api/pages/5/publish" "POST" $cookie $null
Write-Output ("republish: " + $out.Trim())

Write-Output "ALL REVISION E2E CHECKS PASSED"
