# Smoke test for install.ps1 against releases built by scripts/build-release.py:
# install core, add the App, verify, refuse to remove a changed file, install
# Facet's pinned FFmpeg, Node and browser, prove offline skinned media with
# decoded sound, and uninstall without a trace while keeping selected project
# and ~\.facet files (marker, rendered media, summary, recipe manifest and
# recipe receipt) identical by SHA-256. The Linux offline UAT separately
# compares the whole project and recipe trees. With -Next, a newer release, it
# also refuses a plain install of that release, upgrades to it, and rolls back
# to -Release. Changes the user PATH (unless -KeepPath) and the Start menu of
# the account it runs in;
# meant for CI runners. Runs in PowerShell 7 and Windows PowerShell 5.1; -Shell
# picks the one that runs the installer. Records the host architecture and
# executable target separately and gives each run a fresh temporary profile.
#
#   pwsh -File scripts/smoke-installer.ps1 -Release DIR [-Next DIR] [-Installer FILE]
#       [-Shell pwsh|powershell] [-InstallDir DIR] [-KeepPath]
param(
    [Parameter(Mandatory = $true)][string]$Release,
    [string]$Next = '',
    [string]$Installer = (Join-Path $PSScriptRoot '..\install.ps1'),
    [ValidateSet('pwsh', 'powershell')][string]$Shell = 'pwsh',
    [string]$InstallDir = (Join-Path ([IO.Path]::GetTempPath()) ('facet-smoke-' + [Guid]::NewGuid().ToString('N')) | Join-Path -ChildPath 'Facet'),
    [switch]$KeepPath
)
$ErrorActionPreference = 'Stop'
$Installer = (Resolve-Path -LiteralPath $Installer).Path
$version = (Get-Content -Raw (Join-Path $Release 'build-manifest.json') | ConvertFrom-Json).version
$bin = Join-Path $InstallDir 'bin'
$start = Join-Path $env:APPDATA 'Microsoft\Windows\Start Menu\Programs\Facet.lnk'
$pathOption = if ($KeepPath) { @('-NoPath') } else { @() }
$hostArch = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
$hostTarget = switch ($hostArch.ToUpperInvariant()) {
    'AMD64' { 'windows/amd64' }
    'ARM64' { 'windows/arm64' }
    default { 'windows/' + $hostArch.ToLowerInvariant() }
}
$originalUserProfile = $env:USERPROFILE
$originalHome = $env:HOME
$homePath = Join-Path ([IO.Path]::GetTempPath()) ('facet-smoke-home-' + [Guid]::NewGuid().ToString('N'))
$null = New-Item -ItemType Directory -Path $homePath -Force
$env:USERPROFILE = $homePath
$env:HOME = $homePath
foreach ($name in @('FACET_HOME', 'FACET_APP_HOME', 'COMPA_HOME', 'FACET_RECIPES_REGISTRY_URL')) {
    [Environment]::SetEnvironmentVariable($name, $null, 'Process')
}
$project = Join-Path $homePath 'smoke-project'
$null = New-Item -ItemType Directory -Path $project -Force
$marker = Join-Path $project 'project-marker.txt'
$markerText = "facet smoke project data`n"
[IO.File]::WriteAllText($marker, $markerText)

function Invoke-Installer([string[]]$Arguments) {
    & $Shell -NoProfile -ExecutionPolicy Bypass -File $Installer -InstallDir $InstallDir @Arguments
}

function Install-Facet([string[]]$Arguments) {
    Invoke-Installer (@('-Components', 'none') + $Arguments)
    if ($LASTEXITCODE -ne 0) { throw "install.ps1 $($Arguments -join ' ') exited $LASTEXITCODE" }
}

function Assert-Fails([string[]]$Arguments, [string]$Expect) {
    # Windows PowerShell turns redirected stderr into errors, which Stop would throw.
    $ErrorActionPreference = 'Continue'
    $output = Invoke-Installer (@('-Components', 'none') + $Arguments) 2>&1 | Out-String
    if ($LASTEXITCODE -eq 0 -or $output -notmatch $Expect) { throw "install.ps1 $($Arguments -join ' ') should fail with '$Expect': $output" }
}

function Assert-Equal($Actual, $Expected, [string]$What) {
    if ($Actual -ne $Expected) { throw "${What}: got '$Actual', want '$Expected'" }
}

function Get-UserPath { [Environment]::GetEnvironmentVariable('Path', 'User') }

function Get-ReceiptValue([string]$Name) {
    $receipt = Join-Path $InstallDir 'install-receipt.tsv'
    foreach ($line in (Get-Content -LiteralPath $receipt)) {
        $fields = $line -split "`t"
        if ($fields.Count -ge 2 -and $fields[0] -ceq $Name) { return $fields[1] }
    }
    return ''
}

try {
    $pathBefore = Get-UserPath
    Install-Facet (@('-Mode', 'core', '-DistributionDir', $Release) + $pathOption)
    Assert-Equal (& (Join-Path $bin 'facet.exe') version) "facet v$version" 'facet version'
    if (Test-Path -LiteralPath $start) { throw 'core mode made a Start menu entry' }
    if (-not $KeepPath -and (Get-UserPath) -notlike "*$bin*") { throw 'the user PATH does not hold the bin folder' }

    Install-Facet (@('-Mode', 'app', '-NoLaunch', '-DistributionDir', $Release) + $pathOption)
    Assert-Equal (& (Join-Path $bin 'facet-app.exe') version) "facet-app $version" 'facet-app version'
    if (-not (Test-Path -LiteralPath $start)) { throw 'app mode made no Start menu entry' }
    Install-Facet @('-Verify')
    $target = Get-ReceiptValue 'target'
    $commit = Get-ReceiptValue 'commit'
    if (-not $target) { throw 'install receipt records no target' }
    if (-not $commit) { throw 'install receipt records no commit' }
    Write-Host "smoke-installer: host architecture $hostTarget ($hostArch), executable target $target, revision $commit, version $version"
    $upgraded = ''

    if ($Next) {
        $nextVersion = (Get-Content -Raw (Join-Path $Next 'build-manifest.json') | ConvertFrom-Json).version
        $plan = Invoke-Installer @('-Upgrade', '-DistributionDir', $Next, '-DryRun') | Out-String | ConvertFrom-Json
        Assert-Equal $plan.version $nextVersion 'dry-run version'
        Assert-Equal (@($plan.products) -join ',') 'core,app' 'dry-run products'

        Assert-Fails @('-DistributionDir', $Next, '-NoLaunch') 'Run with -Upgrade'
        Install-Facet @('-Upgrade', '-NoLaunch', '-DistributionDir', $Next)
        Assert-Equal (& (Join-Path $bin 'facet.exe') version) "facet v$nextVersion" 'upgraded facet version'
        Install-Facet @('-Verify')

        # Rollback: explicitly downgrade to the tested release with -Upgrade.
        $rollbackPlan = Invoke-Installer @('-Upgrade', '-DistributionDir', $Release, '-DryRun') | Out-String | ConvertFrom-Json
        Assert-Equal $rollbackPlan.version $version 'rollback dry-run version'
        Assert-Equal (@($rollbackPlan.products) -join ',') 'core,app' 'rollback dry-run products'
        Install-Facet @('-Upgrade', '-NoLaunch', '-DistributionDir', $Release)
        Assert-Equal (& (Join-Path $bin 'facet.exe') version) "facet v$version" 'rolled-back facet version'
        Assert-Equal (& (Join-Path $bin 'facet-app.exe') version) "facet-app $version" 'rolled-back facet-app version'
        Install-Facet @('-Verify')
        $upgraded = ", upgrade $version -> $nextVersion, rollback $nextVersion -> $version"
    }

    # Install Facet's pinned copies of the tools the native media proof runs on.
    $facetExe = Join-Path $bin 'facet.exe'
    Write-Host 'smoke-installer: installing pinned ffmpeg, node and browser components'
    & $facetExe install --force ffmpeg node browser
    if ($LASTEXITCODE -ne 0) { throw "facet install --force ffmpeg node browser exited $LASTEXITCODE" }

    $python = Get-Command python -ErrorAction SilentlyContinue
    if (-not $python) { $python = Get-Command python3 -ErrorAction SilentlyContinue }
    if (-not $python) { throw 'python or python3 is required for the media proof' }
    $fixture = Join-Path $PSScriptRoot '..\fixtures\portable-replay'
    $summary = Join-Path $project 'smoke-media-summary.json'
    & $python.Source (Join-Path $PSScriptRoot 'smoke-media.py') `
        --facet $facetExe `
        --home $homePath `
        --root $InstallDir `
        --fixture $fixture `
        --project $project `
        --summary $summary
    if ($LASTEXITCODE -ne 0) { throw "smoke-media.py exited $LASTEXITCODE" }

    $skinned = Join-Path $project 'renders\skinned.mp4'
    $recipePack = Join-Path $homePath '.facet\recipes\scene-player@0.2.0'
    $recipeManifest = Join-Path $recipePack 'scene-player\recipe.json'
    $recipeReceipt = Join-Path $recipePack '.facet-recipe.json'
    if (-not (Test-Path -LiteralPath $marker)) { throw "project marker missing at $marker" }
    if (-not (Test-Path -LiteralPath $skinned)) { throw "media proof left no skinned render at $skinned" }
    if (-not (Test-Path -LiteralPath $summary)) { throw "media proof left no summary at $summary" }
    if (-not (Test-Path -LiteralPath $recipeManifest)) { throw "pinned recipe manifest missing at $recipeManifest" }
    if (-not (Test-Path -LiteralPath $recipeReceipt)) { throw "pinned recipe receipt missing at $recipeReceipt" }
    $markerHash = (Get-FileHash -Algorithm SHA256 -LiteralPath $marker).Hash
    $skinnedHash = (Get-FileHash -Algorithm SHA256 -LiteralPath $skinned).Hash
    $summaryHash = (Get-FileHash -Algorithm SHA256 -LiteralPath $summary).Hash
    $recipeHash = (Get-FileHash -Algorithm SHA256 -LiteralPath $recipeManifest).Hash
    $recipeReceiptHash = (Get-FileHash -Algorithm SHA256 -LiteralPath $recipeReceipt).Hash

    $license = Join-Path $InstallDir 'LICENSE'
    $saved = [IO.File]::ReadAllBytes($license)
    Add-Content -LiteralPath $license -Value 'changed'
    Assert-Fails @('-Uninstall') 'Preserving a modified or missing owned file'
    [IO.File]::WriteAllBytes($license, $saved)

    Install-Facet @('-Uninstall')
    if (Test-Path -LiteralPath $InstallDir) { throw "uninstall left $InstallDir" }
    if (Test-Path -LiteralPath $start) { throw 'uninstall left the Start menu entry' }
    Assert-Equal (Get-UserPath) $pathBefore 'the user PATH after uninstall'
    if (-not (Test-Path -LiteralPath $marker) -or [IO.File]::ReadAllText($marker) -cne $markerText) {
        throw 'uninstall removed or changed project data'
    }
    Assert-Equal (Get-FileHash -Algorithm SHA256 -LiteralPath $marker).Hash $markerHash 'the project marker after uninstall'
    if (-not (Test-Path -LiteralPath $skinned)) { throw 'uninstall removed the rendered project media' }
    Assert-Equal (Get-FileHash -Algorithm SHA256 -LiteralPath $skinned).Hash $skinnedHash 'the rendered project media after uninstall'
    if (-not (Test-Path -LiteralPath $summary)) { throw 'uninstall removed the project summary' }
    Assert-Equal (Get-FileHash -Algorithm SHA256 -LiteralPath $summary).Hash $summaryHash 'the project summary after uninstall'
    if (-not (Test-Path -LiteralPath (Join-Path $homePath '.facet'))) { throw 'uninstall removed ~\.facet state' }
    if (-not (Test-Path -LiteralPath $recipeManifest)) { throw 'uninstall removed the installed ~\.facet recipe' }
    Assert-Equal (Get-FileHash -Algorithm SHA256 -LiteralPath $recipeManifest).Hash $recipeHash 'the installed ~\.facet recipe manifest after uninstall'
    if (-not (Test-Path -LiteralPath $recipeReceipt)) { throw 'uninstall removed the recipe receipt' }
    Assert-Equal (Get-FileHash -Algorithm SHA256 -LiteralPath $recipeReceipt).Hash $recipeReceiptHash 'the recipe receipt after uninstall'

    Write-Host "install.ps1 in ${Shell}: core, App, verify$upgraded, pinned recipe, offline skinned media with decoded sound and selected-file SHA-256 uninstall preservation passed (host $hostTarget, target $target, revision $commit)"
} finally {
    $env:USERPROFILE = $originalUserProfile
    $env:HOME = $originalHome
    if (Test-Path -LiteralPath $homePath) { Remove-Item -LiteralPath $homePath -Recurse -Force -ErrorAction SilentlyContinue }
}
