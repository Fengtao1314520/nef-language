# Runs the 18-case resource-leak matrix (H0-H5 x normal/throw/intentional leak)
# and verifies that clean cases pass while intentional-leak cases are caught.
param(
    [string]$NfExe,
    [int]$Rounds = 50,
    [int]$HttpPort = 18765
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$ownedBuild = $false
$stub = $null

function Start-HttpStub([int]$port) {
    return Start-Job -ScriptBlock {
        param($p)
        $listener = [System.Net.HttpListener]::new()
        $listener.Prefixes.Add("http://127.0.0.1:$p/")
        $listener.Start()
        try {
            while ($true) {
                $ctx = $listener.GetContext()
                $body = [Text.Encoding]::ASCII.GetBytes('ok' * 50)
                $ctx.Response.ContentType = 'text/plain'
                $ctx.Response.ContentLength64 = $body.Length
                $ctx.Response.OutputStream.Write($body, 0, $body.Length)
                $ctx.Response.Close()
            }
        } finally {
            $listener.Stop()
        }
    } -ArgumentList $port
}

try {
    if (-not $NfExe) {
        $tmp = Join-Path ([IO.Path]::GetTempPath()) ("nf-leak-matrix-" + [guid]::NewGuid().ToString('N'))
        New-Item -ItemType Directory -Force -Path $tmp | Out-Null
        $NfExe = Join-Path $tmp 'nf.exe'
        Push-Location (Join-Path $root 'compiler')
        try { go build -o $NfExe ./cmd/nf } finally { Pop-Location }
        if ($LASTEXITCODE -ne 0) { throw 'go build ./cmd/nf failed' }
        $ownedBuild = $true
    }

    $env:LEAK_TEST_FILE = (Resolve-Path (Join-Path $root 'README.md')).Path
    $env:LEAK_HTTP_PORT = [string]$HttpPort
    $env:LEAK_NET_PORT = [string]($HttpPort + 1)
    $env:LEAK_HTTP_URL = "http://127.0.0.1:$HttpPort/ok"

    $stub = Start-HttpStub $HttpPort
    $ready = $false
    for ($i = 0; $i -lt 50; $i++) {
        try {
            $probe = [System.Net.Sockets.TcpClient]::new('127.0.0.1', $HttpPort)
            $probe.Close()
            $ready = $true
            break
        } catch {
            Start-Sleep -Milliseconds 50
        }
    }
    if (-not $ready) { throw "local HTTP stub did not start on port $HttpPort" }

    $raw = & $NfExe test (Join-Path $root 'tests/leak') --leak-check --leak-rounds $Rounds --format json
    $rep = ($raw -join "`n") | ConvertFrom-Json
    $bad = @()
    $clean = 0
    $caught = 0
    foreach ($c in $rep.Cases) {
        $intentional = $c.Case -like '*_leak'
        if ($intentional) {
            if ($c.Status -eq 'failed' -and $c.Leak -and $c.Leak.checked -and -not $c.Leak.passed) {
                $caught++
            } else {
                $bad += "$($c.Case): intentional leak was not caught (status=$($c.Status))"
            }
        } else {
            if ($c.Status -eq 'passed' -and $c.Leak -and $c.Leak.passed) {
                $clean++
            } else {
                $bad += "$($c.Case): expected clean, got status=$($c.Status) err=$($c.Error)"
            }
        }
    }
    Write-Host "leak matrix (rounds=$Rounds): $clean clean passed, $caught intentional leaks caught, $($bad.Count) unexpected"
    if ($bad.Count -gt 0) {
        $bad | ForEach-Object { Write-Host "  $_" }
        exit 1
    }
    if ($clean -ne 12 -or $caught -ne 6) {
        Write-Host "expected 12 clean + 6 intentional cases, got $clean + $caught"
        exit 1
    }
    exit 0
} finally {
    if ($stub) { Stop-Job $stub -ErrorAction SilentlyContinue; Remove-Job $stub -Force -ErrorAction SilentlyContinue }
    if ($ownedBuild -and $NfExe) {
        $dir = Split-Path -Parent $NfExe
        if ($dir -like '*nf-leak-matrix-*') { Remove-Item -Recurse -Force $dir -ErrorAction SilentlyContinue }
    }
}
