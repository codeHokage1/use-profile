# Sets up use-profile on this computer for testing. Run it again any time: it keeps your settings.
# Undo: delete what it lists at the end, and take the line out of VS Code's settings.
param([string]$Second = 'work')
$ErrorActionPreference = 'Stop'
$Second = $Second.ToLower()
if ($Second -notmatch '^[a-z0-9-]+$' -or $Second -eq 'personal' -or $Second -eq 'default') { throw 'Pick another short name for the second account: letters, numbers and dashes.' }
$here = $PSScriptRoot
Get-ChildItem $here -Recurse -File | Unblock-File

Write-Host '1. Checking the program on this computer...'
& (Join-Path $here 'check.exe') '-test.v'
if ($LASTEXITCODE -ne 0) { throw 'A check failed, so nothing was set up. Copy the lines above and report them.' }

Write-Host '2. Copying the program and the plugin...'
$bin = Join-Path $HOME '.local\bin'
$exe = Join-Path $bin 'use-profile.exe'
New-Item -ItemType Directory -Force $bin | Out-Null
if (Test-Path $exe) {
  # A running program cannot be overwritten, but it can be moved aside.
  Get-ChildItem $bin -Filter 'use-profile.old-*.exe' | Remove-Item -ErrorAction SilentlyContinue
  Move-Item $exe (Join-Path $bin ('use-profile.old-' + (Get-Date -Format yyyyMMddHHmmss) + '.exe'))
}
Copy-Item (Join-Path $here 'use-profile.exe') $exe
Copy-Item (Join-Path $here 'use-profile.ps1') $bin -Force
$main = Join-Path $HOME '.claude'
$plugin = Join-Path $main 'skills\use-profile'
foreach ($dir in 'skills', 'projects') { New-Item -ItemType Directory -Force (Join-Path $main $dir) | Out-Null }
New-Item -ItemType Directory -Force $plugin | Out-Null
Copy-Item (Join-Path $here 'mod\*') $plugin -Recurse -Force

Write-Host "3. Preparing the '$Second' account..."
$other = Join-Path $HOME ".claude-$Second"
New-Item -ItemType Directory -Force $other | Out-Null
foreach ($dir in 'skills', 'projects') {
  $link = Join-Path $other $dir
  if (-not (Test-Path $link)) { New-Item -ItemType Junction -Path $link -Target (Join-Path $main $dir) | Out-Null }
}
$settings = Join-Path $HOME '.use-profile'
$config = Join-Path $settings 'config.json'
if (Test-Path $config) { Write-Host "   Kept your settings: $config" }
else {
  New-Item -ItemType Directory -Force $settings | Out-Null
  $label = $Second.Substring(0, 1).ToUpper() + $Second.Substring(1)
  $json = @"
{
  "defaultProfile": "personal",
  "profiles": {
    "personal": { "label": "Personal", "configDir": "~/.claude", "color": "success" },
    "$Second": { "label": "$label", "configDir": "~/.claude-$Second", "color": "merged" }
  },
  "folders": [],
  "tools": {
    "gh": { "kind": "folder", "env": "GH_CONFIG_DIR", "machineOwner": "personal", "login": ["gh", "auth", "login"], "check": ["gh", "auth", "status", "--active"] },
    "railway": { "kind": "key", "env": ["RAILWAY_API_TOKEN"], "command": "railway", "machineOwner": "personal", "check": ["railway", "whoami"] }
  }
}
"@
  # Not Set-Content: Windows PowerShell 5.1 would add a marker that breaks JSON.
  [IO.File]::WriteAllText($config, $json, (New-Object Text.UTF8Encoding $false))
}
& $exe profiles
if ($LASTEXITCODE -ne 0) { throw 'The program could not read its settings.' }

Write-Host ''
Write-Host 'Done. Two steps left:'
Write-Host '  A. In VS Code press Ctrl+Shift+P, open "Preferences: Open User Settings (JSON)", add this line, then restart VS Code:'
Write-Host ('     "claudeCode.claudeProcessWrapper": "' + $exe.Replace('\', '\\') + '",')
Write-Host '  B. For the terminal part, run this in a PowerShell window:'
Write-Host "     . `"$bin\use-profile.ps1`""
Write-Host ''
Write-Host "Added: $exe (and use-profile.ps1 beside it), $settings, $plugin, $other"
