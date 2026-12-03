import CoreGraphics

public enum HotCorner {
    public static let dwell = 0.5

    public static func contains(_ point: CGPoint, in frame: CGRect) -> Bool {
        let fromLeft = point.x - frame.minX
        let fromTop = frame.maxY - point.y
        return (0...2).contains(fromLeft) && (0...2).contains(fromTop)
    }
}
