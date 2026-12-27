# Installs the setup program from dist\, uses it as a person would, updates and
# removes it. It changes the system, so only for GitHub's throwaway machine.
$ErrorActionPreference = 'Continue'
if (-not $env:GITHUB_ACTIONS) { throw 'only on a throwaway machine' }
$setup = (Get-ChildItem dist\sovmesh-*-windows-setup.exe).FullName
$tools = "$env:ProgramFiles\sovmesh\app\resources"; $mesh = "$tools\mesh.exe"; $data = "$env:ProgramData\sovmesh"
$hosts = "$env:SystemRoot\System32\drivers\etc\hosts"
$script:bad = 0
function Check($text, [scriptblock]$what, $seconds = 10) {
  $end = (Get-Date).AddSeconds($seconds)
  do { $r = try { & $what 2>$null } catch { $_ | Out-String; $false }; if ($r -and $r[-1] -ne $false -and $r -ne $false) { "ok    $text"; return }; Start-Sleep -Milliseconds 300 } while ((Get-Date) -lt $end)
  "FAIL  $text"; $script:bad++
}
function Setup($tasks) { $p = Start-Process $setup "/VERYSILENT /SUPPRESSMSGBOXES /NORESTART /TASKS=`"$tasks`" /LOG=setup.log" -Wait -PassThru; $p.ExitCode }

$code = Setup "incoming,path,autostart"
Check "the setup program ends well" { $code -eq 0 }
$run = "HKCU:\Software\Microsoft\Windows\CurrentVersion\Run"
(Get-ItemProperty $run).sovmesh
Check "the icon starts after signing in" { (Get-ItemProperty $run).sovmesh -eq "`"$env:ProgramFiles\sovmesh\sovmesh.exe`" --hidden" }
Check "the service runs" { (Get-Service sovmesh).Status -eq 'Running' }
Check "it answers" { (& $mesh status) -match 'not in a mesh yet' }
Check "the command is in the path" { [Environment]::GetEnvironmentVariable('Path', 'Machine') -like "*$tools*" }
& $mesh init -stun none -port 41944
Check "it is the hub" { (& $mesh status) -match 'is the hub' }
Check "Wintun gives it an address" { (Get-NetIPAddress -IPAddress 10.77.0.1).InterfaceAlias -eq 'mesh0' } 20
Check "every mesh address has its own route" { (Get-NetRoute -DestinationPrefix 10.77.0.9/32).InterfaceAlias -eq 'mesh0' } 1
Check "the names are in the hosts file" { (Get-Content $hosts) -match '^10\.77\.0\.1 .*\.mesh' }

# A second device on the same machine, without an interface of its own.
$d = "$env:TEMP\m2"; New-Item -ItemType Directory $d -Force | Out-Null
Copy-Item $mesh "$d\second.exe" # the setup program closes every mesh.exe
$second = Start-Process "$d\second.exe" "run -tun `"`" -dir $d -socket $d\s" -PassThru -WindowStyle Hidden -RedirectStandardError "$d\log"
$invite = (& $mesh add laptop | Select-String -Pattern 'mesh1-[A-Za-z0-9_-]+' | ForEach-Object { $_.Matches[0].Value } | Select-Object -First 1)
Check "a device joins with the code" { (& $mesh join -socket "$d\s" $invite) -match 'Joined' } 40
Check "the hub sees it" { (& $mesh status) -match 'laptop.*online' } 30
Check "ping by name inside the mesh" { (& $mesh ping -c 1 laptop) -match ' ms ' } 20
# With the network of Windows itself, not the ping inside sovmesh.
function Reach { (ping.exe -n 1 -w 2000 10.77.0.2 | Out-String) -match 'TTL=' }
Check "Windows itself reaches it" { Reach } 20
$card = (Get-NetRoute -DestinationPrefix 0.0.0.0/0 | Select-Object -First 1)
"before"; Find-NetRoute -RemoteIPAddress 10.77.0.2 | Format-List InterfaceAlias, IPAddress, DestinationPrefix, NextHop | Out-String
New-NetRoute -DestinationPrefix 10.77.0.2/32 -InterfaceIndex $card.ifIndex -NextHop $card.NextHop -RouteMetric 1 -PolicyStore ActiveStore | Out-Null
Get-NetRoute -DestinationPrefix 10.77.0.2/32 | Format-Table InterfaceAlias, NextHop, RouteMetric, InterfaceMetric, State | Out-String
"with the other route"; Find-NetRoute -RemoteIPAddress 10.77.0.2 | Format-List InterfaceAlias, IPAddress, DestinationPrefix, NextHop | Out-String
ping.exe -n 1 -w 2000 10.77.0.2
Get-NetAdapter -Name mesh0 | Format-List Status, MediaConnectionState, ifIndex | Out-String
Check "also when a Wi-Fi hands out a route to it" { Reach } 5
Remove-NetRoute -DestinationPrefix 10.77.0.2/32 -InterfaceIndex $card.ifIndex -Confirm:$false
Check "and afterwards" { Reach } 5

# What came with 0.8.
[IO.File]::WriteAllBytes("$d\photo.bin", [byte[]](1..3000000 | ForEach-Object { $_ % 251 }))
& $mesh send laptop "$d\photo.bin"
New-Item -ItemType Directory "$d\in" -Force | Out-Null
Check "a file arrives" { & $mesh get -socket "$d\s" -d "$d\in" | Out-Null; (Get-FileHash "$d\in\photo.bin").Hash -eq (Get-FileHash "$d\photo.bin").Hash } 20
& "$d\second.exe" send -socket "$d\s" hub "$d\photo.bin"
Check "and one comes back" { (& $mesh files) -match 'photo.bin.*from.*done' } 20
Check "the way is safe from quantum computers" { (& $mesh status) -match 'laptop.*pq' } 20
& $mesh access laptop none
Check "a limit works" { (& $mesh status -json) -match '"access": ?"none"' } 10
& $mesh access laptop all
& $mesh check; Check "the network check answers" { (& $mesh check -json) -match '"level"' } 20
& $mesh share internet on
$r = (& "$d\second.exe" use -socket "$d\s" internet on 2>&1) -join ' '; $r
Check "internet through home is refused on Windows" { $r -match 'on Windows' } 1
$env:MESH_TEST_INTERFACE = 'mesh0'
$r = (& go test ./engine -count=1 -run '^TestWindowsRoutes$' -v 2>&1) -join "`n"
Check "routes to a home network" { $r -match 'PASS: TestWindowsRoutes' } 1
if ($r -notmatch 'PASS: TestWindowsRoutes') { $r }
"--- how long the start takes, and the log"
(& $mesh log -all) -match 'adapter|netsh|start\]' | Select-Object -First 12

# Somebody without administrator rights.
$pw = 'Aa1!' + [guid]::NewGuid().ToString('N').Substring(0, 10); net user guest2 $pw /add # Windows asks a question above 14 letters
$cred = [pscredential]::new('guest2', (ConvertTo-SecureString $pw -AsPlainText -Force))
$pub = "$env:PUBLIC\t"; New-Item -ItemType Directory $pub -Force | Out-Null; icacls $pub /grant 'Users:(OI)(CI)M' | Out-Null
function AsGuest($arguments) {
  $p = Start-Process $mesh $arguments -Credential $cred -WorkingDirectory $pub -Wait -PassThru -RedirectStandardOutput "$pub\o" -RedirectStandardError "$pub\e"
  "$($p.ExitCode) " + ((Get-Content "$pub\o", "$pub\e") -join ' ')
}
$r = AsGuest 'status'; $r
Check "another user may look" { $r -match 'is the hub' } 1
$r = AsGuest 'add thief'; $r
Check "but not change anything" { $r -match 'administrator' } 1
$r = AsGuest 'allow guest2'; $r
Check "nor allow it to themselves" { $r -match 'administrator' } 1
& $mesh allow guest2
$r = AsGuest 'add tablet'; $r.Substring(0, [Math]::Min(80, $r.Length))
Check "after being allowed they may" { $r -match 'mesh1-' } 1
$p = Start-Process powershell "-NoProfile -Command `"try { Get-ChildItem $data\state -ErrorAction Stop; 'OPEN' } catch { 'CLOSED' }; try { Remove-Item $data\run\mesh.sock -Force -ErrorAction Stop; 'GONE' } catch { 'KEPT' }`"" -Credential $cred -WorkingDirectory $pub -Wait -PassThru -RedirectStandardOutput "$pub\o"
$r = Get-Content "$pub\o"; "$r"
Check "they cannot read the keys or replace the socket" { ($r -contains 'CLOSED') -and ($r -contains 'KEPT') } 1

# The window starts and stays.
$app = Start-Process "$env:ProgramFiles\sovmesh\sovmesh.exe" -PassThru; Start-Sleep 12
Check "the app runs" { (Get-Process sovmesh).Count -ge 1 } 1
Add-Type -AssemblyName System.Windows.Forms, System.Drawing
try { $b = [Windows.Forms.Screen]::PrimaryScreen.Bounds; $i = New-Object Drawing.Bitmap $b.Width, $b.Height; [Drawing.Graphics]::FromImage($i).CopyFromScreen(0, 0, 0, 0, $i.Size); $i.Save("$PWD\screen.png") } catch { "no picture: $_" }
$again = Start-Process "$env:ProgramFiles\sovmesh\sovmesh.exe" -PassThru
Check "a second start ends by itself" { $again.HasExited } 20

# An update over the running version, and a crash.
$busy = Start-Process $mesh "ping laptop" -PassThru -WindowStyle Hidden # must not stop the update
Remove-ItemProperty $run sovmesh # somebody switches it off in the app
$code = Setup "incoming,path,autostart"
Check "the update ends well" { $code -eq 0 }
Check "an update does not switch the icon on again" { -not (Get-ItemProperty $run).sovmesh } 1
(& $mesh log -all) -match 'adapter' | Select-Object -Last 6
Check "it is still the hub" { (& $mesh status) -match 'is the hub' } 20
Check "the device comes back" { (& $mesh status) -match 'laptop.*online' } 60
Get-Process mesh | Stop-Process -Force
Start-Sleep 1
Check "Windows starts it again after a crash" { (& $mesh status) -match 'is the hub' } 30

Stop-Process $second -Force
$p = Start-Process "$env:ProgramFiles\sovmesh\unins000.exe" '/VERYSILENT /SUPPRESSMSGBOXES /NORESTART' -Wait -PassThru
Check "uninstalled" { -not (Test-Path $mesh) -and -not (Get-Service sovmesh -ErrorAction SilentlyContinue) } 30
Check "names, path and firewall rules are gone" { -not ((Get-Content $hosts) -match 'mesh') -and [Environment]::GetEnvironmentVariable('Path', 'Machine') -notlike '*sovmesh*' -and -not (Get-NetFirewallRule -DisplayName 'sovmesh*' -ErrorAction SilentlyContinue) }
Check "the key stays for the next time" { Test-Path "$data\state" }
if ($script:bad) { Get-Content "$data\state\mesh.log" -Tail 40; Get-Content setup.log -Tail 25; Get-Content "$d\log" -Tail 10; exit 1 }
