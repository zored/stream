$request = $env:ZORED_YMUSIC_REQUEST | ConvertFrom-Json

function Assert-CurrentTrack {
    $session = $manager.GetCurrentSession()
    if (-not $session -or $session.SourceAppUserModelId -cne 'ru.yandex.desktop.music') {
        throw 'Yandex Music is not the current media session'
    }
    $props = Await ($session.TryGetMediaPropertiesAsync()) ([Windows.Media.Control.GlobalSystemMediaTransportControlsSessionMediaProperties])
    if ($props.Title -cne $request.title -or [string]$props.Artist -cne [string]$request.artist) {
        throw 'Current media track changed'
    }
}

function Find-Elements($root, $condition) {
    $found = $elementType.GetMethod('FindAll').Invoke($root, @($descendants, $condition))
    $count = $arrayType.GetProperty('Length').GetValue($found)
    for ($i = 0; $i -lt $count; $i++) {
        $arrayType.GetMethod('GetElement').Invoke($found, @($i))
    }
}

function Name-Condition([string[]]$names) {
    $property = $automationType.GetMethod('CreatePropertyCondition')
    $condition = $property.Invoke($automation, @(30005, $names[0])) # UIA_NamePropertyId
    foreach ($label in $names | Select-Object -Skip 1) {
        $next = $property.Invoke($automation, @(30005, [string]$label))
        $condition = $automationType.GetMethod('CreateOrCondition').Invoke($automation, @($condition, $next))
    }
    $condition
}

function Of-Type($condition, [int]$first, [int]$second) {
    $property = $automationType.GetMethod('CreatePropertyCondition')
    $a = $property.Invoke($automation, @(30003, $first)) # UIA_ControlTypePropertyId
    $b = $property.Invoke($automation, @(30003, $second))
    $types = $automationType.GetMethod('CreateOrCondition').Invoke($automation, @($a, $b))
    $automationType.GetMethod('CreateAndCondition').Invoke($automation, @($condition, $types))
}

try {
    Assert-CurrentTrack
    $labels = if ($request.dislike) {
        @('Dislike', 'Не нравится', 'Убрать дизлайк', 'Remove dislike')
    } else {
        @('Like', 'Нравится', 'Unlike', 'Убрать лайк')
    }
    $windows = @(Get-Process -Name 'Яндекс Музыка' -ErrorAction SilentlyContinue |
        Where-Object { $_.MainWindowHandle -ne [IntPtr]::Zero })

    # Chromium can expose the player through MSAA even when its UIA document is absent.
    Add-Type -AssemblyName Accessibility
    Add-Type -ReferencedAssemblies Accessibility @"
using System;
using System.Collections.Generic;
using System.Runtime.InteropServices;
using Accessibility;

public sealed class YandexLikeButton {
    private const int Self = 0, MaxNodes = 3000, MaxDepth = 64;
    private const int Link = 30, StaticText = 41, PushButton = 43, CheckButton = 44;
    private const int Unavailable = 1, Pressed = 8, Checked = 16, Mixed = 32;
    private readonly IAccessible player;
    private readonly IAccessible button;

    [DllImport("oleacc.dll")]
    private static extern int AccessibleObjectFromWindow(IntPtr window, uint id, ref Guid iid, out IAccessible element);

    [DllImport("oleacc.dll")]
    private static extern int AccessibleChildren(IAccessible element, int start, int count,
        [Out, MarshalAs(UnmanagedType.LPArray, ArraySubType = UnmanagedType.Struct)] object[] children, out int read);

    private YandexLikeButton(IAccessible player, IAccessible button) {
        this.player = player;
        this.button = button;
    }

    public static IEnumerable<YandexLikeButton> Find(IntPtr window, string title, string[] labels) {
        var iid = typeof(IAccessible).GUID;
        IAccessible root;
        if (AccessibleObjectFromWindow(window, unchecked((uint)-4), ref iid, out root) != 0 || root == null)
            yield break;
        foreach (var player in Descendants(root)) {
            var name = player.get_accName(Self);
            if (name != "Player" && name != "Плеер") continue;
            if (!HasTitle(player, title)) continue;
            foreach (var element in Descendants(player)) {
                var role = element.get_accRole(Self);
                var label = element.get_accName(Self);
                if ((Equals(role, PushButton) || Equals(role, CheckButton)) &&
                    Array.IndexOf(labels, label) >= 0)
                    yield return new YandexLikeButton(player, element);
            }
        }
    }

    public string State() {
        var state = button.get_accState(Self);
        if (!(state is int)) return "unknown";
        var flags = (int)state;
        if ((flags & (Unavailable | Mixed)) != 0) return "unknown";
        return (flags & (Pressed | Checked)) != 0 ? "liked" : "none";
    }

    public void Toggle(string title) {
        if (!HasTitle(player, title) || State() == "unknown" || String.IsNullOrEmpty(button.get_accDefaultAction(Self)))
            throw new InvalidOperationException("Track rating is unavailable for the current track");
        button.accDoDefaultAction(Self);
    }

    private static bool HasTitle(IAccessible player, string title) {
        foreach (var node in Descendants(player)) {
            var role = node.get_accRole(Self);
            if (!Equals(role, Link) && !Equals(role, StaticText)) continue;
            var label = (node.get_accName(Self) ?? "").Trim();
            if (label == title || label == "Track " + title || label == "Трек " + title) return true;
        }
        return false;
    }

    private static IEnumerable<IAccessible> Descendants(IAccessible root) {
        var stack = new Stack<Tuple<IAccessible, int>>();
        stack.Push(Tuple.Create(root, 0));
        for (int visited = 0; stack.Count != 0 && visited < MaxNodes; visited++) {
            var item = stack.Pop();
            var element = item.Item1;
            if (item.Item2 != 0) yield return element;
            if (item.Item2 == MaxDepth) continue;
            var children = new object[Math.Min(element.accChildCount, MaxNodes)];
            int read;
            if (children.Length == 0 || AccessibleChildren(element, 0, children.Length, children, out read) < 0) continue;
            for (var i = read - 1; i >= 0; i--) {
                var child = children[i] as IAccessible;
                if (child != null) stack.Push(Tuple.Create(child, item.Item2 + 1));
            }
        }
    }
}
"@
    $msaa = @(foreach ($process in $windows) {
        [YandexLikeButton]::Find($process.MainWindowHandle, $request.title, [string[]]$labels)
    })
    if ($msaa.Count -gt 1) { throw 'More than one matching rating button for the current track' }
    if ($msaa.Count -eq 1) {
        if ($request.press) {
            Assert-CurrentTrack
            $msaa[0].Toggle($request.title)
        } else {
            $msaa[0].State()
        }
        return
    }

    # The managed UIAutomationClient misses Chromium's document in this app.
    # Import the native COM interfaces from Windows into memory.
    Add-Type @"
using System;
using System.Reflection;
using System.Runtime.InteropServices;
using System.Runtime.InteropServices.ComTypes;

public sealed class ZoredUiaTypeLibrary : ITypeLibImporterNotifySink {
    [DllImport("oleaut32.dll", CharSet = CharSet.Unicode)]
    private static extern int LoadTypeLibEx(string file, int mode, out ITypeLib result);

    public static Assembly Import(string path) {
        ITypeLib library;
        Marshal.ThrowExceptionForHR(LoadTypeLibEx(path, 2, out library)); // REGKIND_NONE
        return new TypeLibConverter().ConvertTypeLibToAssembly(library, "ZoredUia.dll", 0,
            new ZoredUiaTypeLibrary(), null, null, "UIAutomationClient", null);
    }

    public void ReportEvent(ImporterEventKind kind, int code, string message) { }
    public Assembly ResolveRef(object library) { return null; }
}
"@
    $library = [ZoredUiaTypeLibrary]::Import("$env:windir\System32\UIAutomationCore.dll")
    $automationType = $library.GetType('UIAutomationClient.IUIAutomation')
    $elementType = $library.GetType('UIAutomationClient.IUIAutomationElement')
    $arrayType = $library.GetType('UIAutomationClient.IUIAutomationElementArray')
    $automation = [Activator]::CreateInstance([Type]::GetTypeFromCLSID([guid]'E22AD333-B25F-460C-83D0-0581107395C9')) # CUIAutomation8
    $descendants = [Enum]::ToObject($library.GetType('UIAutomationClient.TreeScope'), 4)
    $playerCondition = Name-Condition @('Player', 'Плеер')
    $title = $request.title
    $titleCondition = Of-Type (Name-Condition @($title, "Track $title", "Трек $title", "Track $title ", "Трек $title ")) 50020 50005 # Text, Hyperlink
    $likeCondition = Of-Type (Name-Condition $labels) 50000 50002 # Button, CheckBox

    $targets = @(
        foreach ($process in $windows) {
            $window = $automationType.GetMethod('ElementFromHandle').Invoke($automation, @($process.MainWindowHandle))
            foreach ($player in Find-Elements $window $playerCondition) {
                if (-not (Find-Elements $player $titleCondition)) { continue }
                foreach ($button in Find-Elements $player $likeCondition) {
                    @{ player = $player; button = $button }
                }
            }
        }
    )
    if ($targets.Count -ne 1) { throw 'No unique rating button for the current track in the Yandex Music player' }
    $player = $targets[0].player
    $button = $targets[0].button
    $getPattern = $elementType.GetMethod('GetCurrentPattern')
    $toggle = $getPattern.Invoke($button, @(10015)) # UIA_TogglePatternId
    if ($request.press) {
        Assert-CurrentTrack
        if (-not $elementType.GetProperty('CurrentIsEnabled').GetValue($button) -or -not (Find-Elements $player $titleCondition)) {
            throw 'Track rating is unavailable for the current track'
        }
        if ($toggle) {
            $library.GetType('UIAutomationClient.IUIAutomationTogglePattern').GetMethod('Toggle').Invoke($toggle, @())
        } else {
            $invoke = $getPattern.Invoke($button, @(10000)) # UIA_InvokePatternId
            if (-not $invoke) { throw 'Track rating exposes no UI Automation action' }
            $library.GetType('UIAutomationClient.IUIAutomationInvokePattern').GetMethod('Invoke').Invoke($invoke, @())
        }
        return
    }

    $getProperty = $elementType.GetMethod('GetCurrentPropertyValue')
    if ($toggle) {
        switch ($getProperty.Invoke($button, @(30086))) { # UIA_ToggleToggleStatePropertyId
            1 { 'liked'; return }
            0 { 'none'; return }
        }
    }
    $aria = $getProperty.Invoke($button, @(30102)) # UIA_AriaPropertiesPropertyId
    if ($aria -match '(?:^|;)(?:pressed|checked)=true(?:;|$)') { 'liked'; return }
    if ($aria -match '(?:^|;)(?:pressed|checked)=false(?:;|$)') { 'none'; return }
    if ($elementType.GetProperty('CurrentName').GetValue($button) -in @('Unlike', 'Убрать лайк')) { 'liked'; return }
    'unknown'
} catch {
    [Console]::Error.WriteLine($_.Exception.GetBaseException().Message)
    exit 1
}
