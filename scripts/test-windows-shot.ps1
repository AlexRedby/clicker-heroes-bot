# Exercise the shipped CLI against just the repository's game fixture.
# This test owns a real foreground window on a disposable Windows desktop.
$ErrorActionPreference = 'Stop'
if ($env:GITHUB_ACTIONS -ne 'true' -or $env:RUNNER_OS -ne 'Windows') {
    throw 'This UI test requires a Windows Actions runner'
}
Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing

$exe = Join-Path $env:RUNNER_TEMP 'clicker-heroes-bot.exe'
$shot = Join-Path $env:RUNNER_TEMP 'viewport.png'
$stderr = Join-Path $env:RUNNER_TEMP 'shot-stderr.txt'
$fixture = Join-Path $PSScriptRoot '../testdata/hero-panel-max.png'
$source = [Drawing.Image]::FromFile($fixture)
$expected = [Drawing.Bitmap]::new(640, 360)
$form = [Windows.Forms.Form]::new()
try {
    $canvas = [Drawing.Graphics]::FromImage($expected)
    try {
        $canvas.InterpolationMode = [Drawing.Drawing2D.InterpolationMode]::HighQualityBicubic
        $canvas.DrawImage($source, 0, 0, $expected.Width, $expected.Height)
    } finally {
        $canvas.Dispose()
    }

    $form.Text = 'Clicker Heroes - capture test'
    $form.AutoScaleMode = 'None'
    $form.StartPosition = 'CenterScreen'
    $form.ClientSize = $expected.Size
    $form.BackgroundImage = $expected
    $form.BackgroundImageLayout = 'None'
    $form.Show()
    $form.Activate()
    $form.Refresh()
    [Windows.Forms.Application]::DoEvents()

    $process = Start-Process -FilePath $exe -NoNewWindow -PassThru -RedirectStandardError $stderr `
        -ArgumentList '-mode', 'shot', '-windowed', '-delay', '250ms', '-out', ('"' + $shot + '"')
    $deadline = [DateTime]::UtcNow.AddSeconds(20)
    while (!$process.WaitForExit(20)) {
        [Windows.Forms.Application]::DoEvents()
        if ([DateTime]::UtcNow -gt $deadline) {
            $process.Kill()
            throw 'Timed out waiting for the windowed screenshot'
        }
    }
    if ($process.ExitCode -ne 0) {
        throw "Windowed shot failed ($($process.ExitCode)) $(Get-Content $stderr -Raw)"
    }

    $actual = [Drawing.Bitmap]::new($shot)
    if ($actual.Size -ne $expected.Size) {
        throw "Expected a 640x360 viewport, got $($actual.Size)"
    }
    for ($y = 12; $y -lt 360; $y += 31) {
        for ($x = 12; $x -lt 640; $x += 37) {
            $a = $actual.GetPixel($x, $y)
            $b = $expected.GetPixel($x, $y)
            foreach ($channel in 'R', 'G', 'B') {
                if ([Math]::Abs([int]$a.$channel - [int]$b.$channel) -gt 6) {
                    throw "Mismatched viewport pixel ($x, $y) $a, expected $b"
                }
            }
        }
    }
    Write-Output '::notice title=Windowed shot::Verified HUD, client crop and pixels from the built bot'
} catch {
    Write-Output "::error title=Windowed shot::$($_.Exception.Message)"
    throw
} finally {
    if ($actual) { $actual.Dispose() }
    if ($process) { $process.Dispose() }
    $form.Dispose()
    $expected.Dispose()
    $source.Dispose()
}
