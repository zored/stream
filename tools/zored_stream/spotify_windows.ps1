$request = $env:ZORED_YMUSIC_REQUEST | ConvertFrom-Json

function Assert-CurrentTrack {
    $session = $manager.GetCurrentSession()
    if (-not $session -or $session.SourceAppUserModelId -cne 'SpotifyAB.SpotifyMusic_zpdnekdrzrea0!Spotify') {
        throw 'Spotify is not the current media session'
    }
    $props = Await ($session.TryGetMediaPropertiesAsync()) ([Windows.Media.Control.GlobalSystemMediaTransportControlsSessionMediaProperties])
    if ($props.Title -cne $request.title -or [string]$props.Artist -cne [string]$request.artist) {
        throw 'Current media track changed'
    }
}

try {
    Assert-CurrentTrack
    Add-Type -AssemblyName UIAutomationClient
    $windows = @(Get-Process Spotify -ErrorAction SilentlyContinue | Where-Object { $_.MainWindowHandle -ne [IntPtr]::Zero })
    if ($windows.Count -ne 1) { throw 'No unique Spotify window' }
    if ($windows[0].MainWindowTitle -cne ($request.artist + ' - ' + $request.title)) { throw 'Spotify window and media session disagree about the current track' }
    $root = [System.Windows.Automation.AutomationElement]::FromHandle($windows[0].MainWindowHandle)
    $scope = [System.Windows.Automation.TreeScope]::Descendants
    $name = [System.Windows.Automation.AutomationElement]::NameProperty
    $barCondition = [System.Windows.Automation.PropertyCondition]::new($name, 'Now playing bar')
    $bar = $root.FindFirst($scope, $barCondition)
    if (-not $bar) { throw 'Spotify now playing bar is unavailable' }
    $all = $bar.FindAll($scope, [System.Windows.Automation.Condition]::TrueCondition)
    $links = @($all | Where-Object { $_.Current.ControlType -eq [System.Windows.Automation.ControlType]::Hyperlink })
    if ($links.Count -lt 2 -or $links[0].Current.Name -cne $request.title -or $links[1].Current.Name -cne $request.artist) {
        throw 'Spotify player and media session disagree about the current track'
    }
    $buttons = @($all | Where-Object {
        $_.Current.ControlType -eq [System.Windows.Automation.ControlType]::Button -and
        $_.Current.Name -in @('Add to Liked Songs', 'Remove from Liked Songs')
    })
    if ($buttons.Count -ne 1 -or -not $buttons[0].Current.IsEnabled) { throw 'Spotify Like button is unavailable' }
    $button = $buttons[0]
    if ($request.press) {
        Assert-CurrentTrack
        $windows[0].Refresh()
        if ($windows[0].MainWindowTitle -cne ($request.artist + ' - ' + $request.title)) { throw 'Spotify track changed' }
        if ($links[0].Current.Name -cne $request.title -or $links[1].Current.Name -cne $request.artist) { throw 'Spotify track changed' }
        $invoke = $button.GetCurrentPattern([System.Windows.Automation.InvokePattern]::Pattern)
        $invoke.Invoke()
    } elseif ($button.Current.Name -eq 'Remove from Liked Songs') {
        'liked'
    } else {
        'none'
    }
} catch {
    [Console]::Error.WriteLine($_.Exception.GetBaseException().Message)
    exit 1
}
