// Exercise the real callback and pixel copy without a display or TCC access.
#import "../native_darwin.m"
#import <assert.h>
#import <mach/mach_time.h>

API_AVAILABLE(macos(14.0))
@interface TestStream : CHCaptureStream
- (instancetype)initForDisplay:(BOOL)display;
- (void)expectSnapshot:(double)request;
- (BOOL)hasPixels;
@end
@implementation TestStream
- (instancetype)initForDisplay:(BOOL)display {
    if ((self = [super init])) {
        _display = display;
        _size = CGSizeMake(4, 2);
        _running = YES;
    }
    return self;
}
- (void)expectSnapshot:(double)request {
    _stillRequested = request;
}
- (BOOL)hasPixels {
    return _latest != nil;
}
@end

static CMSampleBufferRef makeSample(CVPixelBufferRef buffer, CMTime pts) CF_RETURNS_RETAINED {
    CMVideoFormatDescriptionRef format;
    assert(CMVideoFormatDescriptionCreateForImageBuffer(NULL, buffer, &format) == noErr);
    CMSampleTimingInfo timing = {kCMTimeInvalid, pts, kCMTimeInvalid};
    CMSampleBufferRef frame;
    assert(CMSampleBufferCreateReadyWithImageBuffer(NULL, buffer, format, &timing, &frame) == noErr);
    CFRelease(format);
    return frame;
}

API_AVAILABLE(macos(14.0))
static void emitAt(TestStream *stream, SCFrameStatus status, uint8_t red, BOOL fullSurface,
        double contentScale, uint64_t ticks) {
    size_t width = fullSurface ? 4 : 8, height = fullSurface ? 2 : 5;
    size_t margin = fullSurface ? 0 : 1;
    CVPixelBufferRef buffer;
    assert(CVPixelBufferCreate(NULL, width, height, kCVPixelFormatType_32BGRA, NULL, &buffer) == kCVReturnSuccess);
    assert(CVPixelBufferLockBaseAddress(buffer, 0) == kCVReturnSuccess);
    size_t stride = CVPixelBufferGetBytesPerRow(buffer);
    uint8_t *base = CVPixelBufferGetBaseAddress(buffer);
    memset(base, 0, stride * height);
    for (int y = 0; y < 2; y++) {
        for (int x = 0; x < 4; x++) {
            uint8_t *p = base + (y + margin) * stride + (x + margin) * 4;
            p[0] = x; p[1] = y; p[2] = red;
        }
    }
    CVPixelBufferUnlockBaseAddress(buffer, 0);
    CMSampleBufferRef frame = makeSample(buffer, CMTimeMake(1, 1));
    NSMutableDictionary *meta = ((__bridge NSArray *)CMSampleBufferGetSampleAttachmentsArray(frame, true)).firstObject;
    meta[SCStreamFrameInfoStatus] = @(status);
    meta[SCStreamFrameInfoDisplayTime] = @(ticks);
    meta[SCStreamFrameInfoScaleFactor] = @2;
    meta[SCStreamFrameInfoContentScale] = @(contentScale);
    CGRect rect = fullSurface ? CGRectMake(48, 0, 2, 1) : CGRectMake(0.5, 0.5, 2, 1);
    meta[SCStreamFrameInfoContentRect] = CFBridgingRelease(CGRectCreateDictionaryRepresentation(rect));
    [stream receiveFrame:frame];
    CFRelease(frame);
    CVPixelBufferRelease(buffer);
}

API_AVAILABLE(macos(14.0))
static void emit(TestStream *stream, SCFrameStatus status, uint8_t red, BOOL fullSurface, double contentScale) {
    emitAt(stream, status, red, fullSurface, contentScale, mach_absolute_time());
}

API_AVAILABLE(macos(14.0))
static void checkSnapshots(BOOL display) {
    CVPixelBufferRef buffer;
    assert(CVPixelBufferCreate(NULL, 4, 2, kCVPixelFormatType_32BGRA, NULL, &buffer) == kCVReturnSuccess);
    CMTime pts = CMClockGetTime(CMClockGetHostTimeClock());
    double source = CMTimeGetSeconds(pts);
    CMSampleBufferRef frame = makeSample(buffer, pts);
    CVPixelBufferRelease(buffer);
    CHSample sample;
    char error[128];
    TestStream *stream = [[TestStream alloc] initForDisplay:display];
    [stream expectSnapshot:source - 0.1];
    [stream receiveSnapshot:frame error:nil requested:source - 0.1];
    assert([stream poll:&sample error:error capacity:sizeof(error)] == 1);
    assert(sample.source == source && sample.arrived >= source && sample.sequence == 1);
    ch_release(sample);
    // Neither a repeated timestamp nor an earlier one proves fresh pixels.
    [stream expectSnapshot:source];
    [stream receiveSnapshot:frame error:nil requested:source];
    assert([stream poll:&sample error:error capacity:sizeof(error)] == -1);

    // A snapshot requested while a live sample awaits display can be fresh
    // relative to the request and still predate the retained live source.
    stream = [[TestStream alloc] initForDisplay:display];
    CMTime future = CMTimeAdd(CMClockGetTime(CMClockGetHostTimeClock()), CMTimeMake(5, 1));
    emitAt(stream, SCFrameStatusComplete, 17, display, 1, CMClockConvertHostTimeToSystemUnits(future));
    [stream expectSnapshot:source - 0.1];
    [stream receiveSnapshot:frame error:nil requested:source - 0.1];
    assert([stream poll:&sample error:error capacity:sizeof(error)] == 1);
    assert(sample.source > sample.arrived && sample.sequence == 1);
    ch_release(sample);

    stream = [[TestStream alloc] initForDisplay:display];
    [stream expectSnapshot:source - 0.1];
    [stream close];
    [stream receiveSnapshot:frame error:nil requested:source - 0.1];
    assert(![stream hasPixels]);
    CFRelease(frame);

    stream = [[TestStream alloc] initForDisplay:display];
    [stream expectSnapshot:source];
    emit(stream, SCFrameStatusComplete, 17, display, 1);
    [stream receiveSnapshot:NULL error:nil requested:source];
    assert([stream poll:&sample error:error capacity:sizeof(error)] == 1);
    assert(sample.source > source && sample.sequence == 1);
    ch_release(sample);
    double next = CMTimeGetSeconds(CMClockGetTime(CMClockGetHostTimeClock()));
    [stream expectSnapshot:next];
    [stream receiveSnapshot:NULL error:nil requested:source];
    assert([stream poll:&sample error:error capacity:sizeof(error)] == 1);
    ch_release(sample);
    [stream receiveSnapshot:NULL error:nil requested:next];
    assert([stream poll:&sample error:error capacity:sizeof(error)] == -1);
}

API_AVAILABLE(macos(14.0))
static void checkStream(BOOL display) {
    TestStream *stream = [[TestStream alloc] initForDisplay:display];
    void *handle = (__bridge_retained void *)stream;
    CHSample first, other;
    char error[128];
    // Display samples have no window padding, even when the frame metadata
    // contains a point-space offset or a non-unit content scale.
    double contentScale = display ? 0.5 : 1;
    assert(ch_poll(handle, &first, error, sizeof(error)) == 0);
    emit(stream, SCFrameStatusStarted, 17, display, contentScale);
    assert(ch_poll(handle, &first, error, sizeof(error)) == 1 && first.sequence == 1);
    assert(first.x == !display && first.y == !display);
    emit(stream, SCFrameStatusIdle, 19, display, contentScale);
    assert(ch_poll(handle, &other, error, sizeof(error)) == 1);
    assert(first.sequence == other.sequence && first.source == other.source);
    ch_release(other);
    emit(stream, SCFrameStatusComplete, 21, display, contentScale);
    assert(ch_poll(handle, &other, error, sizeof(error)) == 1);
    assert(other.sequence == 2 && other.source > first.source);
    ch_release(other);
    // The full display surface must have the configured backing size. The
    // window surface can have padding but the crop must be at native scale.
    emit(stream, SCFrameStatusComplete, 23, NO, 0.5);
    assert(ch_poll(handle, &other, error, sizeof(error)) == -1);
    ch_close(handle);
    // Even after the next callback and teardown, the pinned frame
    // must still contain the original crop in packed RGBA order.
    uint8_t out[32];
    assert(!ch_copy(first, out, -1, 2));
    assert(!ch_copy(first, out, 9, 2));
    assert(ch_copy(first, out, 4, 2));
    ch_release(first);
    for (int i = 0; i < 8; i++) {
        assert(out[4*i] == 17 && out[4*i+1] == i/4 && out[4*i+2] == i%4 && out[4*i+3] == 255);
    }

    stream = [[TestStream alloc] initForDisplay:display];
    emit(stream, SCFrameStatusComplete, 25, display, contentScale);
    assert([stream hasPixels]);
    [stream expectSnapshot:ch_now()];
    [stream close];
    emit(stream, SCFrameStatusComplete, 27, display, contentScale);
    assert(![stream hasPixels]);
    assert([stream poll:&other error:error capacity:sizeof(error)] == -1);
}

int main(void) {
    @autoreleasepool {
        if (@available(macOS 14.0, *)) {
            checkStream(NO);
            checkStream(YES);
            checkSnapshots(NO);
            checkSnapshots(YES);
        }
    }
}
