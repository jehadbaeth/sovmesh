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
# A page on a port that nobody would guess.
Set-Content "$d\index.html" '<html><title>Shelf of books</title></html>'
$web = Start-Process python "-m http.server 34567 -d $d" -PassThru -WindowStyle Hidden
Check "the page is there" { (Invoke-WebRequest -UseBasicParsing http://127.0.0.1:34567/).StatusCode -eq 200 } 40
& $mesh services off; & $mesh services on
Check "it finds a web page on this computer" { (& $mesh status) -match 'Shelf of books.*10\.77\.0\.1:34567' } 40
netstat -an -p TCP | Select-String LISTENING | Select-Object -First 25; (& $mesh log -all) -match "services" | Select-Object -Last 5
try { "over the mesh address: " + (Invoke-WebRequest -UseBasicParsing -TimeoutSec 3 http://10.77.0.1:34567/).StatusCode } catch { "not over our own mesh address: $_" }
Stop-Process $web -Force
& $mesh access laptop none
Check "a limit works" { (& $mesh status -json) -match '"access": ?"none"' } 10
& $mesh access laptop all
& $mesh check; Check "the network check answers" { (& $mesh check -json) -match '"level"' } 20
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
$p = Start-Process powershell "-NoProfile -Command `"try { Set-Content $data\run\mesh.sock.who x -ErrorAction Stop; 'CHANGED' } catch { 'KEPT' }`"" -Credential $cred -WorkingDirectory $pub -Wait -PassThru -RedirectStandardOutput "$pub\o2"
Check "nor lead others to a pipe of their own" { (Get-Content "$pub\o2") -contains 'KEPT' } 1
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

# Internet through home. Now this service is the device, and the hub is a second
# program from the same file, because the block lets only that one through.
& $mesh leave
$h = "$env:TEMP\m3"; New-Item -ItemType Directory $h -Force | Out-Null
function Hub { Start-Process $mesh "run -tun `"`" -dir $h -socket $h\s" -PassThru -WindowStyle Hidden -RedirectStandardError "$h\log" }
$hub = Hub
Check "a second hub" { & $mesh init -socket "$h\s" -stun none -port 41945 | Out-Null; (& $mesh status -socket "$h\s") -match 'is the hub' } 20
$invite = (& $mesh add -socket "$h\s" pc | Select-String -Pattern 'mesh1-[A-Za-z0-9_-]+' | ForEach-Object { $_.Matches[0].Value } | Select-Object -First 1)
Check "the service joins it" { (& $mesh join $invite) -match 'Joined' } 60
$card = (Get-NetRoute -DestinationPrefix 0.0.0.0/0 | Sort-Object RouteMetric | Select-Object -First 1)
$own = (Get-NetIPAddress -InterfaceIndex $card.ifIndex -AddressFamily IPv4).IPAddress | Select-Object -First 1
$site = 'https://www.microsoft.com/robots.txt'
# The address of this computer that the connection has used, or nothing.
function Way { $r = curl.exe -4 -s -o NUL -m 8 -w '%{http_code} %{local_ip}' @args $site; "$r" -replace '^000.*', '' }
function Dns($server) { $u = New-Object Net.Sockets.UdpClient (New-Object Net.IPEndPoint ([Net.IPAddress]$own), 0); $u.Client.ReceiveTimeout = 3000
  try { $q = [byte[]](1,2,1,0,0,1,0,0,0,0,0,0,7) + [Text.Encoding]::ASCII.GetBytes('example') + [byte[]](3) + [Text.Encoding]::ASCII.GetBytes('com') + [byte[]](0,0,1,0,1)
    [void]$u.Send($q, $q.Length, $server, 53); $e = New-Object Net.IPEndPoint ([Net.IPAddress]::Any), 0; $u.Receive([ref]$e).Length -gt 0 } catch { $false } finally { $u.Close() } }
# This machine has no IPv6, so it gets a made up address. Sending must work without the block.
New-NetIPAddress -IPAddress 2001:db8::1 -PrefixLength 64 -InterfaceIndex $card.ifIndex -SkipAsSource $false | Out-Null
New-NetNeighbor -IPAddress 2001:db8::2 -LinkLayerAddress '02-00-00-00-00-02' -InterfaceIndex $card.ifIndex -State Permanent | Out-Null
function Six { $u = New-Object Net.Sockets.UdpClient ([Net.Sockets.AddressFamily]::InterNetworkV6); try { [void]$u.Send([byte[]](1..9), 9, '2001:db8::2', 9999); 'sent' } catch { "$_" } finally { $u.Close() } }
function Four { $u = New-Object Net.Sockets.UdpClient (New-Object Net.IPEndPoint ([Net.IPAddress]$own), 0); try { [void]$u.Send([byte[]](1..9), 9, '203.0.113.9', 9999); 'sent' } catch { "$_" } finally { $u.Close() } }
# What Windows says about sending is not enough, so this looks at the network card.
function Seen([scriptblock]$send) {
  pktmon filter remove | Out-Null; pktmon filter add -p 9999 | Out-Null
  pktmon start --capture --comp nics --pkt-size 0 --file-name "$h\p.etl" | Out-Null
  Write-Host "  said: $(& $send)"; Start-Sleep 2; pktmon stop | Out-Null
  pktmon etl2txt "$h\p.etl" --out "$h\p.txt" | Out-Null
  # Only our packet. The recording has hundreds of other lines, and the time in them can also be .9999.
  @(Select-String -Path "$h\p.txt" -Pattern '> (203\.0\.113\.9|2001:db8::2)\.9999\b').Count
}
"before: $(Way), our card has $own"
Check "past home first" { (Way) -match [regex]::Escape($own) } 10
Check "the test for names works without the block" { Dns 1.1.1.1 } 10
Check "so does the test that insists on the card" { (Way --interface $own) -match [regex]::Escape($own) } 10
Check "and the one for IPv6 is seen at the card" { (Seen { Six }) -gt 0 } 40
$n = Seen { Four }; Check "and for IPv4, seen $n times" { $n -gt 0 } 1
& $mesh share -socket "$h\s" internet on
Check "the internet goes through home" { & $mesh use internet on 2>&1 | Out-Null; (Way) -match '10\.77\.0\.' } 60
& $mesh status
Get-NetRoute -DestinationPrefix 0.0.0.0/0, 0.0.0.0/1 -ErrorAction SilentlyContinue | Format-Table InterfaceAlias, DestinationPrefix, RouteMetric, InterfaceMetric | Out-String
Get-DnsClientServerAddress -AddressFamily IPv4 | Format-Table | Out-String
Check "nothing leaves by the network card" { -not (Way --interface $own) } 1
Check "nor a question for a name" { -not (Dns 1.1.1.1) } 1
Check "nor to the name server of the network here" { -not (Dns 168.63.129.16) } 1
$n = Seen { Six }; Check "nor over IPv6, seen $n times" { $n -eq 0 } 1
$n = Seen { Four }; Check "nor over IPv4 from the address of the card, seen $n times" { $n -eq 0 } 1
netsh wfp show filters file="$h\wfp.xml" | Out-Null
$f = ([xml](Get-Content "$h\wfp.xml")).wfpdiag.filters.item | Where-Object { $_.displayData.name -like 'sovmesh: *' }
"$($f.Count) filters"
Check "Windows keeps the block over a restart" { $f.Count -gt 20 -and -not ($f | Where-Object { $_.flags.item -notcontains 'FWPM_FILTER_FLAG_PERSISTENT' }) } 1
Check "names work" { Clear-DnsClientCache; (Resolve-DnsName -Type A -DnsOnly example.com).Count -ge 1 } 10
$t = (Measure-Command { 1..5 | ForEach-Object { Clear-DnsClientCache; Way | Out-Null } }).TotalSeconds / 5; "one page takes $([Math]::Round($t, 2)) s"
Check "and are quick" { $t -lt 3 } 1
Stop-Process $hub -Force
Check "without the hub there is no internet" { -not (Way) } 1
$hub = Hub
Check "it comes back with the hub" { (Way) -match '10\.77\.0\.' } 90
Stop-Service sovmesh; sc.exe start sovmesh | Out-Null # as after a normal restart
Check "also after a restart of the service" { (Way) -match '10\.77\.0\.' } 90
sc.exe failure sovmesh reset= 60 actions= restart/15000 | Out-Null
Get-CimInstance Win32_Process -Filter "Name='mesh.exe'" | Where-Object CommandLine -NotLike '*m3*' | ForEach-Object { Stop-Process -Id $_.ProcessId -Force }
Start-Sleep 2
Check "it stays closed after a crash" { -not (Way) -and -not (Way --interface $own) -and -not (Dns 1.1.1.1) } 1
Check "until the service is back" { (Way) -match '10\.77\.0\.' } 90
sc.exe control sovmesh 128 | Out-Null; Stop-Service sovmesh
Check "it stays closed during an update" { -not (Way) } 1
Start-Service sovmesh
Check "and works afterwards" { (Way) -match '10\.77\.0\.' } 90
& $mesh use internet pause
Check "a pause goes past home" { (Way) -match [regex]::Escape($own) } 15
& $mesh use internet on
Check "and ends" { (Way) -match '10\.77\.0\.' } 30
& $mesh use internet off
Check "switched off, everything is as before" { (Way) -match [regex]::Escape($own) -and (Dns 1.1.1.1) } 30
& $mesh use internet on
Check "on once more" { (Way) -match '10\.77\.0\.' } 30
sc.exe control sovmesh 128 | Out-Null; Stop-Service sovmesh
& $mesh use internet off
Check "there is a way out without the service" { (Way) -match [regex]::Escape($own) } 15
Start-Service sovmesh
Check "the service runs for the last part" { & $mesh use internet on 2>&1 | Out-Null; (Way) -match '10\.77\.0\.' } 60
(& $mesh log -all) -match 'through home|routes|card|block' | Select-Object -Last 30
Stop-Process $hub -Force

$p = Start-Process "$env:ProgramFiles\sovmesh\unins000.exe" '/VERYSILENT /SUPPRESSMSGBOXES /NORESTART' -Wait -PassThru
Check "uninstalled" { -not (Test-Path $mesh) -and -not (Get-Service sovmesh -ErrorAction SilentlyContinue) } 30
Check "the internet works after uninstalling" { (Way) -match [regex]::Escape($own) } 20
netsh wfp show filters file="$h\wfp.xml" | Out-Null
Check "no filter is left" { -not (Select-String -Path "$h\wfp.xml" -Pattern 'sovmesh: ' -Quiet) } 1
Check "names, path and firewall rules are gone" { -not ((Get-Content $hosts) -match 'mesh') -and [Environment]::GetEnvironmentVariable('Path', 'Machine') -notlike '*sovmesh*' -and -not (Get-NetFirewallRule -DisplayName 'sovmesh*' -ErrorAction SilentlyContinue) }
Check "the key stays for the next time" { Test-Path "$data\state" }
if ($script:bad) { Get-Content "$data\state\mesh.log" -Tail 40; Get-Content setup.log -Tail 25; Get-Content "$d\log" -Tail 10; Get-Content "$h\log" -Tail 40; exit 1 }
