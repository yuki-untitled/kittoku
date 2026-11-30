// 画面の中での再生（Mac 版）。ffmpeg で映像（RGB の生の画素）と音声（48kHz ステレオ）を取り出し、
// 音声は AVAudioEngine で鳴らし、映像は音声の進みに合わせて表示する（音声が時計になるので、ずれない）。
// 仕様: docs/spec/playback.md
import AVFoundation
import CoreGraphics
import Foundation

final class Player: @unchecked Sendable {
    let start: Double // 再生を始めた時刻（秒）
    private let fps: Double
    private let w, h: Int
    private let video = Process()
    private let audio = Process()
    private let engine = AVAudioEngine()
    private let node = AVAudioPlayerNode()
    private let format: AVAudioFormat
    private let lock = NSLock()
    private var frames: [(Double, CGImage)] = [] // 表示を待つフレーム（時刻と絵）
    private var videoEnded = false
    private var hasAudio = false
    private var noAudio = false // 音声が無い・読めない（経過時間を時計にする）
    private var stopped = false
    private let wallStart = Date()
    // 先に読んでおくフレームの数（8）と、先に渡しておく音声の数（0.1 秒 × 10）。
    // 初めの値を 0 にして init で数を足す（初めの値より小さいまま捨てると、libdispatch がアプリを止めるため）。
    private let frameSlots = DispatchSemaphore(value: 0)
    private let audioSlots = DispatchSemaphore(value: 0)

    init?(ffmpeg: String, info: [String: Any], start: Double) {
        guard let vArgs = info["video"] as? [String], let aArgs = info["audio"] as? [String],
              let w = info["w"] as? Int, let h = info["h"] as? Int, let fps = info["fps"] as? Double,
              let rate = info["rate"] as? Double, w > 0, h > 0,
              let fmt = AVAudioFormat(standardFormatWithSampleRate: rate, channels: 2) else { return nil }
        self.start = start
        self.fps = fps
        self.w = w
        self.h = h
        self.format = fmt
        for _ in 0..<8 { frameSlots.signal() }
        for _ in 0..<10 { audioSlots.signal() }
        for (p, args) in [(video, vArgs), (audio, aArgs)] {
            p.executableURL = URL(fileURLWithPath: ffmpeg)
            p.arguments = args
            p.standardOutput = Pipe()
            p.standardError = FileHandle.nullDevice
        }
        engine.attach(node)
        engine.connect(node, to: engine.mainMixerNode, format: fmt)
    }

    func run() throws {
        try video.run()
        try audio.run()
        try engine.start() // 音を鳴らし始めるのは、最初の音声を渡してから（readAudio）
        let vOut = (video.standardOutput as! Pipe).fileHandleForReading
        let aOut = (audio.standardOutput as! Pipe).fileHandleForReading
        Thread.detachNewThread { [self] in readVideo(vOut) }
        Thread.detachNewThread { [self] in readAudio(aOut) }
    }

    func stop() {
        lock.lock()
        stopped = true
        lock.unlock()
        for p in [video, audio] where p.isRunning { p.terminate() }
        node.stop()
        engine.stop()
        frameSlots.signal()
        audioSlots.signal()
    }

    /// いま再生している時刻（秒）。音声があれば音声の進み、無ければ経過時間で決める。
    /// 音声が届くまで（最初の 1 秒）は、始めの時刻のまま待つ。
    var now: Double {
        lock.lock()
        let (hasAudio, noAudio) = (self.hasAudio, self.noAudio)
        lock.unlock()
        if hasAudio, let t = node.lastRenderTime, let pt = node.playerTime(forNodeTime: t) {
            return start + max(0, Double(pt.sampleTime) / pt.sampleRate)
        }
        let waited = Date().timeIntervalSince(wallStart)
        if noAudio || waited > 1 {
            return start + waited
        }
        return start
    }

    /// 時刻 t までに表示するべき最後のフレームを取り出す（無ければ nil）。ended は、映像を出し切ったか。
    func frame(at t: Double) -> (image: CGImage?, ended: Bool) {
        lock.lock()
        defer { lock.unlock() }
        var img: CGImage?
        while let f = frames.first, f.0 <= t {
            img = f.1
            frames.removeFirst()
            frameSlots.signal()
        }
        return (img, videoEnded && frames.isEmpty)
    }

    private var isStopped: Bool {
        lock.lock()
        defer { lock.unlock() }
        return stopped
    }

    private func readVideo(_ fh: FileHandle) {
        let size = w * h * 3
        var k = 0
        let space = CGColorSpaceCreateDeviceRGB()
        while !isStopped {
            guard let d = readFull(fh, size) else { break }
            guard let provider = CGDataProvider(data: d as CFData),
                  let img = CGImage(width: w, height: h, bitsPerComponent: 8, bitsPerPixel: 24, bytesPerRow: w * 3,
                                    space: space, bitmapInfo: CGBitmapInfo(rawValue: 0), provider: provider,
                                    decode: nil, shouldInterpolate: true, intent: .defaultIntent) else { break }
            frameSlots.wait()
            if isStopped { break }
            lock.lock()
            frames.append((start + Double(k) / fps, img))
            lock.unlock()
            k += 1
        }
        lock.lock()
        videoEnded = true
        lock.unlock()
    }

    private func readAudio(_ fh: FileHandle) {
        let chunk = Int(format.sampleRate / 10) // 0.1 秒ずつ
        while !isStopped {
            guard let d = readFull(fh, chunk * 8, allowShort: true), d.count >= 8 else { break }
            let n = d.count / 8
            guard let buf = AVAudioPCMBuffer(pcmFormat: format, frameCapacity: AVAudioFrameCount(n)),
                  let ch = buf.floatChannelData else { break }
            buf.frameLength = AVAudioFrameCount(n)
            d.withUnsafeBytes { raw in
                let f = raw.bindMemory(to: Float.self)
                for i in 0..<n { // 左右交互 → 左右別々
                    ch[0][i] = f[2 * i]
                    ch[1][i] = f[2 * i + 1]
                }
            }
            audioSlots.wait()
            if isStopped { break }
            node.scheduleBuffer(buf) { [weak self] in self?.audioSlots.signal() }
            lock.lock()
            let first = !hasAudio
            hasAudio = true
            lock.unlock()
            if first { node.play() }
        }
        lock.lock()
        if !hasAudio { noAudio = true }
        lock.unlock()
    }

    private func readFull(_ fh: FileHandle, _ n: Int, allowShort: Bool = false) -> Data? {
        var d = Data()
        while d.count < n {
            guard let part = try? fh.read(upToCount: n - d.count), !part.isEmpty else {
                return allowShort && !d.isEmpty ? d : nil
            }
            d.append(part)
        }
        return d
    }
}
