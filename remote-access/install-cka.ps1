#Requires -Version 5.1
$ErrorActionPreference = 'Stop'
foreach ($tool in 'ssh','ssh-keygen') {
    Get-Command $tool -CommandType Application -ErrorAction Stop | Out-Null
}
$dir = Join-Path $HOME '.ssh'
$key = Join-Path $dir 'cka_remote'
$known = Join-Path $dir 'cka_remote_hosts'
$config = Join-Path $dir 'config'
$template = Join-Path $PSScriptRoot 'cka.conf.example'
[void][IO.Directory]::CreateDirectory($dir)
if (Test-Path $config) {
    ssh -G -F $config cka | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Invalid SSH configuration.' }
    if (Select-String -LiteralPath $config -Quiet -Pattern '^\s*Host[\s=]+([^#]*\s)?cka(\s|$)') {
        throw "Host cka already exists. Try ssh cka or review $config."
    }
}

$line = Read-Host 'Paste the connection line from approve.sh'
$pattern = '^([a-z_][a-z0-9_-]*)@([A-Za-z0-9][A-Za-z0-9.-]*) (ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAI[A-Za-z0-9+/]{43})$'
if ($line -cnotmatch $pattern) { throw 'Invalid connection line.' }
$userName = $Matches[1]
$server = $Matches[2]
$pin = 'cka-remote ' + $Matches[3]
if (Test-Path $known) {
    if ([IO.File]::ReadAllText($known).TrimEnd() -cne $pin) { throw 'Different server key. No changes made.' }
} else {
    [IO.File]::WriteAllText($known, $pin + [Environment]::NewLine, [Text.Encoding]::ASCII)
}

if (!(Test-Path $key) -and !(Test-Path "$key.pub")) {
    Write-Host 'Choose a passphrase for this device.'
    ssh-keygen -q -t ed25519 -f $key -C cka-device
    if ($LASTEXITCODE -ne 0) { throw 'Key generation failed.' }
}
if (!(Test-Path $key) -or !(Test-Path "$key.pub")) { throw 'Incomplete key pair. Refusing to overwrite.' }
ssh-keygen -lf "$key.pub"
if ($LASTEXITCODE -ne 0) { throw 'Invalid public key.' }
Write-Host 'Copy only the following public key to approve.sh on the trusted computer.'
Write-Host (([IO.File]::ReadAllText("$key.pub") -split '\s+')[0..1] -join ' ')
[void](Read-Host 'Press Enter after approval.')

ssh -F none -i $key -o IdentitiesOnly=yes -o IdentityAgent=none -o HostKeyAlias=cka-remote `
    -o 'UserKnownHostsFile=~/.ssh/cka_remote_hosts' -o StrictHostKeyChecking=yes `
    -o ConnectTimeout=10 "$userName@$server" kubectl get nodes
if ($LASTEXITCODE -ne 0) { throw 'Access check failed. Alias not added.' }
$block = [IO.File]::ReadAllText($template).Replace('REMOTE_USER', $userName).Replace('REMOTE_HOST', $server)
[IO.File]::AppendAllText($config, [Environment]::NewLine + $block, [Text.Encoding]::ASCII)
$settings = ssh -G -F $config cka
if ($LASTEXITCODE -ne 0) { throw 'Invalid SSH configuration.' }
foreach ($option in "hostname $server","user $userName",'port 22','hostkeyalias cka-remote','stricthostkeychecking true') {
    if ($settings -notcontains $option) { throw "Conflicting SSH option ($option)." }
}
ssh -o ConnectTimeout=10 cka kubectl get nodes
if ($LASTEXITCODE -ne 0) { throw 'Alias check failed. Review earlier Host or Include settings.' }
Write-Host 'Connected. Run ssh cka to open your lab.'
