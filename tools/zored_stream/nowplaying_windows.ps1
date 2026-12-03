$null = [Windows.Storage.Streams.DataReader, Windows.Storage.Streams, ContentType=WindowsRuntime]
Add-Type @'
using System;
using System.Collections.Concurrent;
using System.Threading;
public static class MediaCommands {
    public static readonly ConcurrentQueue<string> Queue = new ConcurrentQueue<string>();
    public static void Start() {
        var thread = new Thread(() => {
            var portText = Environment.GetEnvironmentVariable("ZORED_MEDIA_PORT");
            var listener = new System.Net.Sockets.TcpListener(System.Net.IPAddress.Loopback, String.IsNullOrEmpty(portText) ? 47133 : Int32.Parse(portText));
            listener.Start();
            while (true) {
                using (var client = listener.AcceptTcpClient())
                using (var input = new System.IO.StreamReader(client.GetStream())) {
                    var line = input.ReadLine();
                    if (line != null) Queue.Enqueue(line);
                }
            }
        });
        thread.IsBackground = true;
        thread.Start();
    }
}
'@
[MediaCommands]::Start()
$artKey = ''
$art = ''
while ($true) {
    try {
        if ($env:ZORED_MEDIA_PARENT -and -not (Get-Process -Id $env:ZORED_MEDIA_PARENT -ErrorAction SilentlyContinue)) { break }
        $session = $manager.GetCurrentSession()
        $line = $null
        while ([MediaCommands]::Queue.TryDequeue([ref]$line)) {
            if ($line -match '^seek ([0-9.]+)$') {
                if (-not $session) {
                    [Console]::Error.WriteLine('now playing: no media session to seek')
                    continue
                }
                $seconds = [double]::Parse($Matches[1], [System.Globalization.CultureInfo]::InvariantCulture)
                $accepted = Await ($session.TryChangePlaybackPositionAsync([long]($seconds * 10000000))) ([bool])
                if (-not $accepted) { [Console]::Error.WriteLine('now playing: player rejected seek') }
            } elseif ($session -and $line -eq 'play') {
                $null = Await ($session.TryPlayAsync()) ([bool])
            } elseif ($session -and $line -eq 'pause') {
                $null = Await ($session.TryPauseAsync()) ([bool])
            }
        }
        if ($session) {
            $props = Await ($session.TryGetMediaPropertiesAsync()) ([Windows.Media.Control.GlobalSystemMediaTransportControlsSessionMediaProperties])
            $info = $session.GetPlaybackInfo()
            $timeline = $session.GetTimelineProperties()
            $key = $session.SourceAppUserModelId + "`n" + $props.Artist + "`n" + $props.Title
            if ($key -ne $artKey) {
                $art = ''
                try {
                if ($props.Thumbnail) {
                    $stream = Await ($props.Thumbnail.OpenReadAsync()) ([Windows.Storage.Streams.IRandomAccessStreamWithContentType])
                    $streamType = [Windows.Storage.Streams.IRandomAccessStream]
                    $inputStream = $streamType.GetMethod('GetInputStreamAt').Invoke($stream, @([uint64]0))
                    $size = $streamType.GetProperty('Size').GetValue($stream)
                    $reader = [Windows.Storage.Streams.DataReader]::new($inputStream)
                    $null = Await ($reader.LoadAsync([uint32]$size)) ([uint32])
                    $bytes = [byte[]]::new($size)
                    $reader.ReadBytes($bytes)
                    $reader.Dispose()
                    Add-Type -AssemblyName System.Drawing
                    $input = [System.IO.MemoryStream]::new($bytes)
                    $image = [System.Drawing.Image]::FromStream($input)
                    $scale = [math]::Min(1.0, 160.0 / [math]::Max($image.Width, $image.Height))
                    $thumb = [System.Drawing.Bitmap]::new([math]::Max(1, [int]($image.Width * $scale)), [math]::Max(1, [int]($image.Height * $scale)))
                    $graphics = [System.Drawing.Graphics]::FromImage($thumb)
                    $graphics.InterpolationMode = [System.Drawing.Drawing2D.InterpolationMode]::HighQualityBicubic
                    $graphics.DrawImage($image, 0, 0, $thumb.Width, $thumb.Height)
                    $output = [System.IO.MemoryStream]::new()
                    $jpeg = [System.Drawing.Imaging.ImageCodecInfo]::GetImageEncoders() | Where-Object MimeType -eq 'image/jpeg'
                    $quality = [System.Drawing.Imaging.EncoderParameters]::new(1)
                    $quality.Param[0] = [System.Drawing.Imaging.EncoderParameter]::new([System.Drawing.Imaging.Encoder]::Quality, [long]85)
                    $thumb.Save($output, $jpeg, $quality)
                    $art = [Convert]::ToBase64String($output.ToArray())
                    $quality.Dispose(); $graphics.Dispose(); $thumb.Dispose(); $image.Dispose(); $input.Dispose(); $output.Dispose()
                }
                $artKey = $key
                } catch {
                    [Console]::Error.WriteLine("now playing artwork: $_")
                }
            }
            $playing = $info.PlaybackStatus -eq [Windows.Media.Control.GlobalSystemMediaTransportControlsSessionPlaybackStatus]::Playing
            $rate = if ($playing -and $null -ne $info.PlaybackRate) { [double]$info.PlaybackRate } elseif ($playing) { 1.0 } else { 0.0 }
            $value = @{title=$props.Title; artist=$props.Artist; app=$session.SourceAppUserModelId; playing=$playing;
                artwork=$art; duration=$timeline.EndTime.TotalSeconds; elapsed=$timeline.Position.TotalSeconds;
                rate=$rate; at=$timeline.LastUpdatedTime.ToUnixTimeMilliseconds()/1000.0}
        } else {
            $artKey = ''; $art = ''
            $value = @{title=''; artist=''; app=''; playing=$false; artwork=''; duration=0; elapsed=0; rate=0; at=0}
        }
        [Console]::Out.WriteLine(($value | ConvertTo-Json -Compress))
    } catch {
        [Console]::Error.WriteLine("now playing: $_")
    }
    Start-Sleep -Milliseconds 500
}
