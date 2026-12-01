$ErrorActionPreference = 'Stop'
$root = 'F:\Git\SyncCat-learning'
$files = Get-ChildItem -Path $root -Recurse -Include *.html | Sort-Object FullName

Write-Output "=== 文件清单 ==="
foreach ($f in $files) {
  $kb = [math]::Round($f.Length / 1KB, 1)
  Write-Output ("{0,-52} {1,8} KB" -f $f.FullName.Replace($root + '\',''), $kb)
}

Write-Output ""
Write-Output "=== 结构检查 ==="
foreach ($f in $files) {
  $t = Get-Content $f.FullName -Raw -Encoding UTF8
  $secOpen = ([regex]::Matches($t, '<section')).Count
  $secClose = ([regex]::Matches($t, '</section>')).Count
  $figOpen = ([regex]::Matches($t, 'class="figure"')).Count
  $svgOpen = ([regex]::Matches($t, '<svg')).Count
  $quizItems = ([regex]::Matches($t, 'class="quiz-item"')).Count
  $correct = ([regex]::Matches($t, 'data-correct')).Count
  $status = 'OK'
  if ($secOpen -ne $secClose) { $status = "section 不平衡($secOpen/$secClose)" }
  if ($figOpen -ne $svgOpen) { $status += " figure/svg 不匹配($figOpen/$svgOpen)" }
  Write-Output ("{0,-46} section {1}/{2}  figure {3}  svg {4}  quiz {5}  correct {6}  -> {7}" -f `
    $f.Name, $secOpen, $secClose, $figOpen, $svgOpen, $quizItems, $correct, $status)
}

Write-Output ""
Write-Output "=== 属性内多余直双引号检查 ==="
$bad = 0
foreach ($f in $files) {
  $lines = Get-Content $f.FullName -Encoding UTF8
  for ($i = 0; $i -lt $lines.Count; $i++) {
    if ($lines[$i] -match '(data-ok|data-no|data-ok"|data-no")=') {
      $m = [regex]::Matches($lines[$i], '(data-(?:ok|no))="([^"]*)"')
      foreach ($x in $m) {
        $rest = $lines[$i]
        $after = $rest.Substring($x.Index + $x.Length)
        if ($after -match '^[a-zA-Z-]+=' ) { Write-Output ("  截断风险 {0}:{1}" -f $f.Name, ($i+1)); $bad++ }
      }
    }
  }
}
if ($bad -eq 0) { Write-Output "  未发现属性截断风险" } else { Write-Output "  发现 $bad 处问题" }

Write-Output ""
Write-Output "=== 本地链接目标存在性 ==="
$all = @{}
foreach ($f in $files) { $all[$f.FullName] = $true }
$missing = 0
foreach ($f in $files) {
  $t = Get-Content $f.FullName -Raw -Encoding UTF8
  foreach ($m in [regex]::Matches($t, 'href="(\.\./[^"]+|[0-9a-zA-Z\-]+\.html)"')) {
    $rel = $m.Groups[1].Value
    $target = Join-Path $f.DirectoryName $rel
    $resolved = [System.IO.Path]::GetFullPath($target)
    if (-not (Test-Path $resolved)) {
      Write-Output ("  缺失: {0} -> {1}" -f $f.Name, $rel)
      $missing++
    }
  }
}
if ($missing -eq 0) { Write-Output "  所有本地链接均可解析" } else { Write-Output "  缺失 $missing 个" }

Write-Output ""
Write-Output "=== 外部引用检查（应为空） ==="
foreach ($f in $files) {
  $t = Get-Content $f.FullName -Raw -Encoding UTF8
  foreach ($m in [regex]::Matches($t, 'href="(https?://[^"]+)"')) {
    if ($m.Groups[1].Value -notmatch 'syncthing\.net|tailscale\.com|wireguard\.com|github\.com|rfc-editor|datatracker') {
      Write-Output ("  非官方来源待人工确认: {0} -> {1}" -f $f.Name, $m.Groups[1].Value)
    }
  }
}
Write-Output "  (以上无输出即全部指向官方一手来源)"
