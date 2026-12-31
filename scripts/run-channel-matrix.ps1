# Verifies #15: Channel<T> checker/backend tests, nf test --leak-check on channel
# fixtures, and the 4-thread small-allocation contention baseline.
param([string]$NfExe)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$tmp = $null

try {
    if (-not $NfExe) {
        $tmp = Join-Path ([IO.Path]::GetTempPath()) ("nf-channel-" + [guid]::NewGuid().ToString('N'))
        New-Item -ItemType Directory -Force -Path $tmp | Out-Null
        $NfExe = Join-Path $tmp 'nf.exe'
        Push-Location (Join-Path $root 'compiler')
        try { go build -o $NfExe ./cmd/nf } finally { Pop-Location }
        if ($LASTEXITCODE -ne 0) { throw 'go build ./cmd/nf failed' }
    }

    Push-Location (Join-Path $root 'compiler')
    try {
        go test ./internal/check -run TestChannel -count=1
        if ($LASTEXITCODE -ne 0) { throw 'checker channel tests failed' }
        go test ./internal/lower -run TestChannel -count=1
        if ($LASTEXITCODE -ne 0) { throw 'lower channel E2E tests failed' }
    } finally { Pop-Location }

    $raw = & $NfExe test (Join-Path $root 'tests/channel') --leak-check --leak-rounds 2 --format json
    $rep = ($raw -join "`n") | ConvertFrom-Json
    $bad = @()
    foreach ($c in $rep.Cases) {
        if ($c.Status -ne 'passed' -or -not $c.Leak -or -not $c.Leak.passed -or $c.Leak.t2.channels -ne 0) {
            $bad += "$($c.Case): status=$($c.Status) leak=$($c.Leak.passed) channels=$($c.Leak.t2.channels) err=$($c.Error)"
        }
    }
    Write-Host "channel leak-check: $($rep.Cases.Count) cases, $($bad.Count) unexpected"
    if ($bad.Count -gt 0) {
        $bad | ForEach-Object { Write-Host "  $_" }
        exit 1
    }

    $benchDir = if ($tmp) { $tmp } else { Join-Path ([IO.Path]::GetTempPath()) ("nf-bench-" + [guid]::NewGuid().ToString('N')) }
    if (-not (Test-Path $benchDir)) { New-Item -ItemType Directory -Force -Path $benchDir | Out-Null }
    $bench = Join-Path $benchDir 'alloc4.nf'
    Set-Content -Path $bench -Encoding UTF8 -Value @'
class Cell {
    n:int
}
method worker(take seed:int):int {
    let total:int = 0
    for (i:int from 0 until 50000) {
        let c:Cell = new Cell(n: i)
        total = total + c.n
    }
    return total
}
let t0:Thread<int> = thread.start(worker, 0)
let t1:Thread<int> = thread.start(worker, 1)
let t2:Thread<int> = thread.start(worker, 2)
let t3:Thread<int> = thread.start(worker, 3)
console.print(t0.wait() + t1.wait() + t2.wait() + t3.wait())
'@
    $best = [double]::MaxValue
    for ($i = 0; $i -lt 3; $i++) {
        $ms = (Measure-Command { & $NfExe run $bench | Out-Null }).TotalMilliseconds
        if ($ms -lt $best) { $best = $ms }
    }
    Write-Host ("4-thread x 50,000 small allocations: best {0:F0} ms (budget 3000 ms)" -f $best)
    if ($best -gt 3000) {
        Write-Host 'Small-allocation contention regressed beyond budget'
        exit 1
    }
    exit 0
} finally {
    if ($tmp) { Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue }
}
