param(
  [Parameter(Mandatory = $true)][string]$Path,
  [Parameter(Mandatory = $true)][string]$RecapFile
)

$ErrorActionPreference = 'Stop'
$enc = New-Object System.Text.UTF8Encoding($false)

$t = Get-Content -Raw -Encoding UTF8 $Path

# 1) 删除所有 .quiz 所在的 section 区块
$quizSection = '(?s)<section[^>]*>\s*<div class="quiz"[^>]*>.*?</section>'
$before = $t
$t = [regex]::Replace($t, $quizSection, '')

# 2) 删除 quiz.js 引用
$t = $t -replace '(?m)^\s*<script src="\.\./assets/quiz\.js"></script>\s*$', ''

# 3) 在「延伸阅读」之前插入要点回顾（若尚未插入）
$recap = (Get-Content -Raw -Encoding UTF8 $RecapFile).Trim()
if ($t -notmatch '本课要点回顾') {
  $anchor = '(?m)^\s*<section>\s*$'
  $idx = $t.IndexOf('<h2>延伸阅读</h2>')
  if ($idx -lt 0) { throw "未找到『延伸阅读』锚点：$Path" }
  # 回退到该 h2 所属 section 的起点
  $secStart = $t.LastIndexOf('<section>', $idx)
  if ($secStart -lt 0) { throw "未找到 section 起点：$Path" }
  $t = $t.Substring(0, $secStart) + $recap + "`r`n" + $t.Substring($secStart)
}

# 4) 清理多余空行
$t = $t -replace "(\r?\n){3,}", "`r`n`r`n"

[System.IO.File]::WriteAllText($Path, $t, $enc)
Write-Output ("已处理: {0}" -f $Path)
Write-Output ("  quiz 区块是否已清除: {0}" -f (-not ($t -match 'class="quiz"')))
Write-Output ("  是否含要点回顾: {0}" -f ($t -match '本课要点回顾'))
Write-Output ("  是否仍引用 quiz.js: {0}" -f ($t -match 'quiz\.js'))
