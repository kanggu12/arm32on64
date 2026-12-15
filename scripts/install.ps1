# Install arm32on64 on Windows from a GitHub release. Each release carries this script as
# its windows-installer.ps1, with the release written in here and below, and installs that
# release:
#
#   irm https://github.com/kanggu12/arm32on64/releases/download/vX.Y.Z/arm32on64-X.Y.Z-windows-installer.ps1 | iex
#
# Settings, all optional, as environment variables:
#   ARM32ON64_VERSION   release to install (default: the release this script came with;
#                       this copy in the repository installs the latest)
#   ARM32ON64_BIN_DIR   where the executable goes (default: %LOCALAPPDATA%\Programs\arm32on64)
#   ARM32ON64_BASE_URL  where releases are downloaded from (mirrors, tests)
#
# Everything runs in a script block of its own: run through iex, the script shares the
# caller's session, and a failure must end the install, not the person's PowerShell
# window, nor leave settings like ErrorActionPreference behind.
& {
  $ErrorActionPreference = 'Stop'
  # Windows PowerShell 5.1 speaks only older TLS unless told otherwise.
  [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

  # The release this script installs. scripts/installers.sh writes it into the copy each
  # release carries; empty here, so a run from the repository installs the latest.
  $release = ''

  $repo = 'kanggu12/arm32on64'
  $base = if ($env:ARM32ON64_BASE_URL) { $env:ARM32ON64_BASE_URL } else { "https://github.com/$repo/releases/download" }
  $binDir = $env:ARM32ON64_BIN_DIR
  if (-not $binDir) {
    # A service or a CI step may set next to no variables: Windows itself knows the folder then.
    $local = if ($env:LOCALAPPDATA) { $env:LOCALAPPDATA } else { [Environment]::GetFolderPath('LocalApplicationData') }
    if (-not $local) { throw 'arm32on64 install: LOCALAPPDATA is not set: set ARM32ON64_BIN_DIR to the folder to put arm32on64 in' }
    $binDir = Join-Path $local 'Programs\arm32on64'
  }

  # The machine's own processor, in the words of the release's file names. An x64
  # PowerShell on an ARM PC reports AMD64 in its environment, so the system is asked
  # first; Windows PowerShell on an older .NET has only the environment.
  $machine = ''
  try { $machine = [string][Runtime.InteropServices.RuntimeInformation]::OSArchitecture } catch { }
  if (-not $machine) { $machine = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE } }
  $arch = switch -Regex ($machine) {
    '^(X64|AMD64)$' { 'x64' }
    '^(Arm64|ARM64)$' { 'arm64' }
    '^$' { throw 'arm32on64 install: Windows does not say which processor this PC has: set PROCESSOR_ARCHITECTURE to AMD64 or ARM64' }
    default { throw "arm32on64 install: no release for $machine" }
  }

  # The release asked for, else the one this script came with, else the latest: where
  # github.com/<repo>/releases/latest redirects.
  $version = $env:ARM32ON64_VERSION
  if (-not $version) { $version = $release }
  if (-not $version) {
    try {
      $req = [Net.WebRequest]::Create("https://github.com/$repo/releases/latest")
      $req.Method = 'HEAD'
      $resp = $req.GetResponse()
      $url = $resp.ResponseUri.AbsoluteUri
      $resp.Close()
    } catch {
      throw 'arm32on64 install: could not find the latest release; on a network that cannot reach GitHub, set ARM32ON64_BASE_URL and ARM32ON64_VERSION'
    }
    # With no release published yet, GitHub lands on the list of releases instead.
    if ($url -notmatch '/releases/tag/(.+)$') { throw 'arm32on64 install: no release published yet; set ARM32ON64_VERSION or build from source' }
    $version = $Matches[1]
  }
  # A release typed without its v is the same release.
  if (-not $version.StartsWith('v')) { $version = "v$version" }
  # The version goes into file names and addresses: nothing else may ride along.
  if ($version -notmatch '^v[A-Za-z0-9.+-]+$') { throw "arm32on64 install: not a release: $version" }

  # Every file of a release starts with the name and the version, without its v, and the
  # archive holds a folder of the same name: arm32on64-0.1.0-windows-x64.
  $plain = $version.Substring(1)
  $name = "arm32on64-$plain-windows-$arch"
  $archive = "$name.zip"
  $sums = "arm32on64-$plain-checksums.txt"
  $tmp = Join-Path ([IO.Path]::GetTempPath()) ('arm32on64-' + [Guid]::NewGuid().ToString('N'))
  New-Item -ItemType Directory -Path $tmp | Out-Null
  try {
    Write-Host "downloading $archive"
    $wc = New-Object Net.WebClient
    try {
      $wc.DownloadFile("$base/$version/$archive", (Join-Path $tmp $archive))
      $wc.DownloadFile("$base/$version/$sums", (Join-Path $tmp $sums))
    } catch {
      throw "arm32on64 install: could not download $archive from $base/$version"
    }
    # The release's checksums. Get-FileHash is missing from some PowerShell setups, so the
    # hash is computed directly.
    $line = Get-Content (Join-Path $tmp $sums) | Where-Object { $_ -match (' ' + [regex]::Escape($archive) + '$') } | Select-Object -First 1
    if (-not $line) { throw "arm32on64 install: $archive is not in $sums" }
    $want = ($line -split ' ')[0]
    $sha = [Security.Cryptography.SHA256]::Create()
    $stream = [IO.File]::OpenRead((Join-Path $tmp $archive))
    try { $got = -join ($sha.ComputeHash($stream) | ForEach-Object { $_.ToString('x2') }) } finally { $stream.Close() }
    if ($got -ne $want) { throw "arm32on64 install: checksum mismatch for ${archive}: the download is not the release's file" }

    # Unpacked by .NET itself. Expand-Archive is a script of PowerShell 5.1's, and where no
    # script may run, as Windows is set up when new, it does not load.
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    [IO.Compression.ZipFile]::ExtractToDirectory((Join-Path $tmp $archive), (Join-Path $tmp 'x'))
    # The executable, out of the archive's folder.
    $new = Join-Path $tmp "x\$name\arm32on64.exe"
    if (-not (Test-Path $new)) { throw "arm32on64 install: $archive holds no $name\arm32on64.exe" }
    # It runs on this PC, and says which release it is, before it takes the place of the one
    # there: a download that does not run leaves the program that was installed.
    # A program Windows cannot start at all (made for another processor) throws, one that starts and fails exits with
    # a status: both say the same.
    try { $installed = & $new --version } catch { $LASTEXITCODE = 1 }
    if ($LASTEXITCODE -ne 0) { throw "arm32on64 install: the downloaded program does not run on this PC" }
    New-Item -ItemType Directory -Path $binDir -Force | Out-Null
    $exe = Join-Path $binDir 'arm32on64.exe'
    # Copies an earlier upgrade moved aside, once nothing runs them any more.
    Get-ChildItem -Path $binDir -Filter 'arm32on64.exe.*.old' -ErrorAction SilentlyContinue | Remove-Item -Force -ErrorAction SilentlyContinue
    # Windows writes no file over a program that is running (the interface, left open),
    # but it moves one: the running copy goes on under its new name, and the next install
    # removes it.
    if (Test-Path $exe) {
      $aside = "$exe.$([DateTime]::Now.ToString('yyyyMMddHHmmss')).old"
      Move-Item $exe $aside -Force
      try {
        Copy-Item $new $exe -Force
      } catch {
        # The new copy did not land: the old one goes back, so the PATH still finds a program.
        Move-Item $aside $exe -Force
        throw
      }
      Remove-Item $aside -Force -ErrorAction SilentlyContinue
    } else {
      Copy-Item $new $exe -Force
    }
  } finally {
    Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
  }

  Write-Host "installed $installed in $binDir"

  # The user's PATH gets the folder once, for terminals opened from now on. It is read and
  # written as it is stored, so entries like %USERPROFILE%\bin keep their variables. A PATH
  # stored as a plain string stays one; any other, or a new one, is one Windows expands.
  $key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment', $true)
  try {
    $userPath = [string]$key.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
    $kind = [Microsoft.Win32.RegistryValueKind]::ExpandString
    if ($null -ne $key.GetValue('Path') -and $key.GetValueKind('Path') -eq [Microsoft.Win32.RegistryValueKind]::String) {
      $kind = [Microsoft.Win32.RegistryValueKind]::String
    }
    $entries = @($userPath -split ';' | Where-Object { $_ })
    if (-not ($entries | Where-Object { [Environment]::ExpandEnvironmentVariables($_).TrimEnd('\') -eq $binDir.TrimEnd('\') })) {
      $key.SetValue('Path', (@($entries + $binDir) -join ';'), $kind)
      # Tell Windows the environment changed, so new terminals see it: setting a variable
      # through .NET sends that message.
      [Environment]::SetEnvironmentVariable('ARM32ON64_INSTALLING', '1', 'User')
      [Environment]::SetEnvironmentVariable('ARM32ON64_INSTALLING', $null, 'User')
      Write-Host "added $binDir to your PATH; open a new terminal to run arm32on64 by name"
    }
  } finally {
    $key.Close()
  }
}
