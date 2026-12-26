param([Parameter(Mandatory)][string] $Fixture)

# The disposable Windows runner hosts only a pre-rendered game fixture.
$ErrorActionPreference = 'Stop'
if ($env:GITHUB_ACTIONS -ne 'true' -or $env:RUNNER_OS -ne 'Windows') {
    throw 'This UI test requires a Windows Actions runner'
}
Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing

$expected = [Drawing.Image]::FromFile($Fixture)
$form = [Windows.Forms.Form]::new()
try {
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
    [Console]::WriteLine('ready')
    $deadline = [DateTime]::UtcNow.AddSeconds(25)
    while ([DateTime]::UtcNow -lt $deadline -and ![IO.File]::Exists("$Fixture.done")) {
        [Windows.Forms.Application]::DoEvents()
        Start-Sleep -Milliseconds 15
    }
} finally {
    $form.Dispose()
    $expected.Dispose()
}
