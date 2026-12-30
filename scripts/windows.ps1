# Run from PowerShell with Go and Git for Windows on PATH.
$ErrorActionPreference = 'Stop'
$profileDir = Join-Path ([IO.Path]::GetTempPath()) ("Argos Windows " + [guid]::NewGuid())
$saved = @{}
Push-Location (Join-Path $PSScriptRoot '..')
try {
    if ((go env GOOS) -ne 'windows' -or (go env GOARCH) -ne 'amd64') {
        throw 'Run the Windows x64 checks with native Windows x64 Go.'
    }
    $unformatted = gofmt -l cmd internal
    if ($LASTEXITCODE -or $unformatted) { throw "Check Go formatting: $unformatted" }
    go vet ./...
    if ($LASTEXITCODE) { throw 'go vet failed' }

    # Keep tests and smoke checks away from existing sessions and hooks.
    foreach ($key in 'GOPATH','HOME','USERPROFILE','XDG_STATE_HOME','XDG_CONFIG_HOME') {
        $saved[$key] = [Environment]::GetEnvironmentVariable($key)
    }
    $env:GOPATH = go env GOPATH
    $null = New-Item -ItemType Directory -Path $profileDir
    $env:USERPROFILE = $env:HOME = $profileDir
    $env:XDG_STATE_HOME = Join-Path $profileDir 'state'
    $env:XDG_CONFIG_HOME = Join-Path $profileDir 'config'

    # Tests of symlinks, POSIX modes and /bin/sh skip themselves on Windows.
    go test -race ./...
    if ($LASTEXITCODE) { throw 'Windows tests failed' }

    go build -trimpath -ldflags '-s -w' -o dist/argos.exe ./cmd/argos
    if ($LASTEXITCODE) { throw 'Build failed' }
    & .\dist\argos.exe --version
    if ($LASTEXITCODE) { throw 'Cannot start argos.exe' }
    $exe = (Resolve-Path .\dist\argos.exe).Path
    $work = (New-Item -ItemType Directory -Path (Join-Path $profileDir 'test checkout')).FullName
    Push-Location $work
    try {
        & $exe init --user
        if ($LASTEXITCODE) { throw 'Monitoring setup failed' }
        & $exe validate
        if ($LASTEXITCODE) { throw 'Monitoring configuration is invalid' }
        git init -q
        if ($LASTEXITCODE) { throw 'Cannot initialize temporary repository' }
        '' | & $exe init
        if ($LASTEXITCODE) { throw 'Project setup failed' }
        & $exe verify
        if ($LASTEXITCODE) { throw 'Project verification failed' }
        $event = @{
            hook_event_name='PreToolUse'; cwd=$work; session_id='test'; agent_id='build'
            tool_name='read'; tool_input=@{ path=(Join-Path $work '.ENV') }
        }
        $answer = $event | ConvertTo-Json -Compress | & $exe guard --scope=project --adapter=opencode | ConvertFrom-Json
        if ($LASTEXITCODE -or $answer.hookSpecificOutput.permissionDecision -ne 'deny') {
            throw 'Expected a blocked secret read'
        }
    } finally {
        Pop-Location
    }
    $zip = 'dist/argos-windows-x64.zip'
    Compress-Archive -Path dist/argos.exe, LICENSE, docs/windows.md -DestinationPath $zip -Force
    $hash = (Get-FileHash -Algorithm SHA256 $zip).Hash
    "$hash  argos-windows-x64.zip" | Set-Content -Encoding ascii "$zip.sha256"
    Write-Output "$zip SHA256: $hash"
} finally {
    Pop-Location
    foreach ($key in $saved.Keys) {
        [Environment]::SetEnvironmentVariable($key, $saved[$key])
    }
    if (Test-Path -LiteralPath $profileDir) { Remove-Item -LiteralPath $profileDir -Recurse -Force }
}
