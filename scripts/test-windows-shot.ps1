param([Parameter(Mandatory)][string] $Fixture)

# The disposable Windows runner hosts only a pre-rendered game fixture.
$ErrorActionPreference = 'Stop'
if ($env:GITHUB_ACTIONS -ne 'true' -or $env:RUNNER_OS -ne 'Windows' -or $env:RUNNER_ENVIRONMENT -ne 'github-hosted') {
    throw 'This UI test requires a GitHub-hosted Windows runner'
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
    # Report what the client actually received. Only a left-button release
    # after a matching press changes the pixels captured by the bot.
    $script:press = $null
    $script:marker = $null
    $form.Add_Paint({
        param($sender, $eventArgs)
        if ($null -ne $script:marker) {
            $eventArgs.Graphics.FillRectangle($script:marker, 470, 210, 12, 12)
        }
    })
    $form.Add_MouseDown({
        param($sender, $eventArgs)
        if ($eventArgs.Button -eq 'Left') {
            $script:press = $eventArgs.Location
            $script:dragged = $false
        }
    })
    $form.Add_MouseMove({
        param($sender, $eventArgs)
        if ($null -ne $script:press -and $eventArgs.Button -eq 'Left' -and !$eventArgs.Location.Equals($script:press)) {
            $script:dragged = $true
        }
    })
    $form.Add_MouseUp({
        param($sender, $eventArgs)
        if ($null -eq $script:press -or $eventArgs.Button -ne 'Left') { return }
        $kind = if ($script:dragged) { 'drag' } else { 'click' }
        $script:marker = if ($script:dragged) { [Drawing.Brushes]::Cyan } else { [Drawing.Brushes]::Magenta }
        $sender.Refresh()
        [Console]::WriteLine(('{0} {1} {2} {3} {4}' -f $kind, $script:press.X, $script:press.Y, $eventArgs.X, $eventArgs.Y))
        $script:press = $null
    })
    $form.Show()
    $form.Activate()
    $form.Refresh()
    [Windows.Forms.Application]::DoEvents()
    [Console]::WriteLine('ready')
    $deadline = [DateTime]::UtcNow.AddSeconds(35)
    while ([DateTime]::UtcNow -lt $deadline -and ![IO.File]::Exists("$Fixture.done")) {
        [Windows.Forms.Application]::DoEvents()
        Start-Sleep -Milliseconds 15
    }
} finally {
    $form.Dispose()
    $expected.Dispose()
}
