param([Parameter(Mandatory)][string] $Pattern)

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $false
go test -count=1 -v -tags customenv -run $Pattern ./internal/bot 2>&1 | Tee-Object -Variable report
$status = $LASTEXITCODE

# Expose only Go test names in public annotations. Subtest names and
# assertion messages can contain file paths or captured window details.
if ($status -ne 0) {
    foreach ($line in $report) {
        if ($line -match '^--- FAIL: (Test\w+) ') {
            Write-Output "::error title=Bot test::$($Matches[1]) failed"
        }
    }
} elseif (!($report -match '^--- PASS: Test')) {
    Write-Output '::error title=Bot test::No bot tests passed for this filter'
    exit 1
}
exit $status
