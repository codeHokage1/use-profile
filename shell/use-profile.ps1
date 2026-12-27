# use-profile, terminal side: each terminal follows its folder's profile, or the one set with use-profile.
# Dot-source it from $PROFILE. Keep this file plain ASCII: Windows PowerShell 5.1 misreads anything else.
$global:ProfileManagerBin = if ($env:USE_PROFILE_BIN) { $env:USE_PROFILE_BIN } else { Join-Path $HOME '.local\bin\use-profile.exe' }

function global:Update-ClaudeProfile([string]$Want) {
  $global:ProfileManagerFolder = $PWD.ProviderPath
  $before = [Console]::OutputEncoding
  try {
    [Console]::OutputEncoding = New-Object System.Text.UTF8Encoding $false
    if ($Want) { $lines = & $global:ProfileManagerBin env --powershell $Want }
    else { $lines = & $global:ProfileManagerBin env --powershell }
  } finally { [Console]::OutputEncoding = $before }
  if ($LASTEXITCODE -ne 0) { return $false }
  Invoke-Expression ($lines -join "`n")
  return $true
}

function global:use-profile {
  if ($args.Count -eq 0) {
    if ($env:CLAUDE_PROFILE_PIN) { "This terminal uses $env:CLAUDE_PROFILE_LABEL (set with use-profile)." }
    else { "This terminal uses $env:CLAUDE_PROFILE_LABEL (follows the folder)." }
  }
  elseif (@('login', 'status', 'current', 'profiles') -contains $args[0]) { & $global:ProfileManagerBin @args }
  elseif (Update-ClaudeProfile $args[0]) {
    if ($args[0] -eq 'default') { "This terminal follows the folder again: $env:CLAUDE_PROFILE_LABEL." }
    else { "This terminal uses $env:CLAUDE_PROFILE_LABEL. Other terminals are unchanged." }
  }
}

function global:claude {
  if ($MyInvocation.ExpectingInput) { $input | & $global:ProfileManagerBin claude @args }
  else { & $global:ProfileManagerBin claude @args }
}

if (-not $global:ProfileManagerPrompt) { $global:ProfileManagerPrompt = $function:prompt }
function global:prompt {
  $last = $global:LASTEXITCODE
  if ($PWD.Provider.Name -eq 'FileSystem' -and $PWD.ProviderPath -ne $global:ProfileManagerFolder) { [void](Update-ClaudeProfile) }
  $color = if (@('green', 'blue', 'magenta', 'yellow') -contains $env:CLAUDE_PROFILE_COLOR) { $env:CLAUDE_PROFILE_COLOR } else { 'gray' }
  Write-Host "[$env:CLAUDE_PROFILE] " -NoNewline -ForegroundColor $color
  $global:LASTEXITCODE = $last
  & $global:ProfileManagerPrompt
}
[void](Update-ClaudeProfile)
