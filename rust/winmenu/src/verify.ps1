$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.IO.Compression.FileSystem
$dir = $env:FOLDARC_SAMPLE
$file = Join-Path $dir ((Split-Path $dir -Leaf) + '.zip')
$timer = [Diagnostics.Stopwatch]::StartNew()
while (!(Test-Path -LiteralPath $file)) {
    if ($timer.Elapsed.TotalSeconds -gt 20) { throw "No output at $file" }
    Start-Sleep -Milliseconds 100
}
$zip = [IO.Compression.ZipFile]::OpenRead($file)
try {
    if ($zip.Entries.Count -ne 2) { throw 'Expected two files' }
    foreach ($source in Get-ChildItem -LiteralPath $dir -Filter '*.txt') {
        $entry = $zip.GetEntry($source.Name)
        $reader = [IO.StreamReader]::new($entry.Open())
        try {
            if ($reader.ReadToEnd() -cne [IO.File]::ReadAllText($source.FullName)) { throw 'Content mismatch' }
        } finally { $reader.Dispose() }
    }
} finally { $zip.Dispose() }
while (Get-CimInstance Win32_Process -Filter "Name='FoldArc.exe'" | Where-Object {
    $_.ExecutablePath -eq $env:FOLDARC_REGISTERED_EXE -and $_.CommandLine.Contains($dir)
}) {
    if ($timer.Elapsed.TotalSeconds -gt 25) { throw 'Test process still running' }
    Start-Sleep -Milliseconds 200
}
Write-Output "Verified ZIP and process exit for $dir"
