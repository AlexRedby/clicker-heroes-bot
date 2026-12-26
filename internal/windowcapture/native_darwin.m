//go:build darwin && cgo

#import "native_darwin.h"
#import <ScreenCaptureKit/ScreenCaptureKit.h>
#import <CoreMedia/CoreMedia.h>
#import <CoreVideo/CoreVideo.h>
#import <math.h>

// Keep OS callbacks entirely on the native side. No callback holds a Go
// pointer. A late discovery/start completion cannot reopen a closed stream.
API_AVAILABLE(macos(14.0))
@interface CHCaptureStream : NSObject <SCStreamOutput, SCStreamDelegate> {
    SCStream *_stream;
    SCContentFilter *_filter;
    SCStreamConfiguration *_config;
    double _stillRequested;
    BOOL _display, _closed, _running;
    NSString *_failure;
    CGSize _size;
    id _latest;
    CHSample _info;
}
- (void)start:(pid_t)pid target:(uint32_t)target bounds:(CGRect)bounds size:(CGSize)size;
- (int)poll:(CHSample *)sample error:(char *)error capacity:(int)capacity;
- (BOOL)refresh;
- (void)close;
@end

@implementation CHCaptureStream
- (void)fail:(NSString *)message {
    @synchronized (self) {
        _latest = nil;
        if (!_closed && !_failure) _failure = message;
    }
}

- (void)start:(pid_t)pid target:(uint32_t)target bounds:(CGRect)bounds size:(CGSize)size {
    _size = size;
    _display = pid == 0;
    __weak CHCaptureStream *weakSelf = self;
    [SCShareableContent getShareableContentExcludingDesktopWindows:YES onScreenWindowsOnly:YES
        completionHandler:^(SCShareableContent *content, NSError *error) {
        CHCaptureStream *owner = weakSelf;
        if (!owner) return;
        if (error) { [owner fail:error.localizedDescription]; return; }
        if (pid == 0) {
            for (SCDisplay *candidate in content.displays) {
                if (candidate.displayID == target && CGRectEqualToRect(candidate.frame, bounds)) {
                    [owner begin:[[SCContentFilter alloc] initWithDisplay:candidate excludingWindows:@[]]];
                    return;
                }
            }
            [owner fail:@"display ID or bounds changed"];
            return;
        }
        for (SCWindow *candidate in content.windows) {
            if (candidate.windowID == target && candidate.owningApplication.processID == pid &&
                CGRectEqualToRect(candidate.frame, bounds)) {
                [owner begin:[[SCContentFilter alloc] initWithDesktopIndependentWindow:candidate]];
                return;
            }
        }
        [owner fail:@"game window, process or bounds changed"];
    }];
}

- (void)begin:(SCContentFilter *)filter {
    if (!_display) {
        CGSize points = filter.contentRect.size;
        if (round(points.width * filter.pointPixelScale) != _size.width ||
            round(points.height * filter.pointPixelScale) != _size.height) {
            [self fail:@"window backing scale changed"];
            return;
        }
    }
    SCStreamConfiguration *config = [SCStreamConfiguration new];
    config.width = _size.width;
    config.height = _size.height;
    config.pixelFormat = kCVPixelFormatType_32BGRA;
    config.colorSpaceName = kCGColorSpaceSRGB;
    config.showsCursor = NO;
    if (_display) {
        // The entire display goes into the backing size supplied by the
        // caller. This also covers scaled Retina modes.
        config.captureResolution = SCCaptureResolutionBest;
        config.preservesAspectRatio = NO;
    } else {
        config.ignoreShadowsSingleWindow = YES;
    }
    config.shouldBeOpaque = YES;
    config.capturesAudio = NO;
    config.minimumFrameInterval = CMTimeMake(1, 10);
    config.queueDepth = 3;
    SCStream *stream = [[SCStream alloc] initWithFilter:filter configuration:config delegate:self];
    dispatch_queue_t queue = dispatch_queue_create("bot.screen.capture", DISPATCH_QUEUE_SERIAL);
    // Serialize submission, not completion, with close. Late discovery
    // must not register an output or start capture after a pause.
    @synchronized (self) {
        if (_closed) return;
        NSError *error = nil;
        if (![stream addStreamOutput:self type:SCStreamOutputTypeScreen sampleHandlerQueue:queue error:&error]) {
            _failure = error.localizedDescription ?: @"cannot register capture stream";
            return;
        }
        _stream = stream;
        _filter = filter;
        _config = config;
        __weak CHCaptureStream *weakSelf = self;
        [stream startCaptureWithCompletionHandler:^(NSError *err) {
            CHCaptureStream *owner = weakSelf;
            if (err) { [owner fail:err.localizedDescription]; return; }
            if (owner) {
                @synchronized (owner) {
                    if (!owner->_closed && !owner->_failure) {
                        owner->_running = YES;
                        return;
                    }
                }
            }
            [stream stopCaptureWithCompletionHandler:nil];
        }];
    }
}

- (void)stream:(SCStream *)stream didStopWithError:(NSError *)error {
    [self fail:error.localizedDescription ?: @"capture stream stopped"];
}

- (void)stream:(SCStream *)stream didOutputSampleBuffer:(CMSampleBufferRef)sample
        ofType:(SCStreamOutputType)type {
    if (type == SCStreamOutputTypeScreen) [self receiveFrame:sample];
}

- (void)receiveFrame:(CMSampleBufferRef)sample {
    @autoreleasepool {
        double arrived = ch_now();
        if (!CMSampleBufferIsValid(sample)) return;
        NSArray *items = (__bridge NSArray *)CMSampleBufferGetSampleAttachmentsArray(sample, false);
        NSDictionary *info = items.firstObject;
        NSNumber *status = info[SCStreamFrameInfoStatus];
        if (status && status.integerValue == SCFrameStatusIdle) return;
        BOOL started = status && status.integerValue == SCFrameStatusStarted;
        if (!status || (!started && status.integerValue != SCFrameStatusComplete)) {
            [self fail:@"capture target is blank, suspended or unavailable"];
            return;
        }
        CVPixelBufferRef buffer = CMSampleBufferGetImageBuffer(sample);
        uint64_t ticks = [info[SCStreamFrameInfoDisplayTime] unsignedLongLongValue];
        // Some versions emit a start marker without an image. A fully
        // populated Started sample can be the only frame of a static target.
        id rawRect = info[SCStreamFrameInfoContentRect];
        if (started && (!buffer || !ticks || (!_display && !rawRect))) return;
        if (!buffer || CVPixelBufferGetPixelFormatType(buffer) != kCVPixelFormatType_32BGRA || !ticks) {
            [self fail:@"invalid capture frame format or time"];
            return;
        }
        size_t width = CVPixelBufferGetWidth(buffer), height = CVPixelBufferGetHeight(buffer);
        double x = 0, y = 0;
        if (_display) {
            // This filter fills the whole surface. ContentRect and ScaleFactor
            // describe content in points, which can differ from the display's
            // configured backing dimensions.
            if (width != _size.width || height != _size.height) {
                [self fail:@"display frame size differs from backing size"];
                return;
            }
        } else {
            CGRect rect;
            double scale = [info[SCStreamFrameInfoScaleFactor] doubleValue];
            double contentScale = [info[SCStreamFrameInfoContentScale] doubleValue];
            if (![rawRect isKindOfClass:NSDictionary.class] ||
                !CGRectMakeWithDictionaryRepresentation((__bridge CFDictionaryRef)rawRect, &rect) ||
                !(scale >= 1 && scale <= 4 && fabs(contentScale - 1) < 0.001 &&
                  fabs(rect.size.width * scale - _size.width) < 1 &&
                  fabs(rect.size.height * scale - _size.height) < 1)) {
                [self fail:@"invalid window frame metadata or changed content size"];
                return;
            }
            x = round(rect.origin.x * scale);
            y = round(rect.origin.y * scale);
            if (!(x >= 0 && y >= 0 && x + _size.width <= width && y + _size.height <= height)) {
                [self fail:@"window content outside backing surface"];
                return;
            }
        }
        // displayTime is WindowServer's mach_absolute_time, independent of
        // queue delay. Retain one surface instead of copying every callback.
        double source = CMTimeGetSeconds(CMClockMakeHostTimeFromSystemUnits(ticks));
        @synchronized (self) {
            if (_closed || _failure || source <= _info.source) return;
            // A live frame supersedes a pending snapshot. Its late error
            // or timeout must not tear down the recovered stream.
            if (source > _stillRequested) _stillRequested = 0;
            _latest = (__bridge id)buffer;
            _info = (CHSample){
                .sequence = _info.sequence + 1, .source = source, .arrived = arrived,
                .x = (int)x, .y = (int)y,
            };
        }
    }
}

- (void)receiveSnapshot:(CMSampleBufferRef)sample error:(NSError *)error requested:(double)request {
    double arrived = ch_now();
    @synchronized (self) {
        if (_closed || _failure || _stillRequested != request) return;
        _stillRequested = 0;
        if (error || !sample || !CMSampleBufferIsValid(sample)) {
            _failure = error.localizedDescription ?: @"capture snapshot unavailable";
            return;
        }
        // Screenshot samples can lack stream attachments. Require a
        // host-clock PTS after this request and the exact backing size.
        double pts = CMTimeGetSeconds(CMSampleBufferGetPresentationTimeStamp(sample));
        CVPixelBufferRef buffer = CMSampleBufferGetImageBuffer(sample);
        if (!(pts > request && pts <= ch_now()) || !buffer ||
            CVPixelBufferGetPixelFormatType(buffer) != kCVPixelFormatType_32BGRA ||
            CVPixelBufferGetWidth(buffer) != _size.width ||
            CVPixelBufferGetHeight(buffer) != _size.height) {
            _failure = @"invalid capture snapshot size, format or time";
            return;
        }
        // A live sample can carry an upcoming display time while a snapshot
        // requested afterward has a source time that precedes that display.
        if (pts <= _info.source) return;
        _latest = (__bridge id)buffer;
        _info = (CHSample){.sequence = _info.sequence + 1, .source = pts, .arrived = arrived};
    }
}

// A static target may emit only Idle events. Request a real snapshot of it.
- (BOOL)refresh {
    @synchronized (self) {
        if (!_running || _closed || _failure) return NO;
        double now = ch_now();
        if (_stillRequested) {
            if (now - _stillRequested > 2) _failure = @"capture snapshot timed out";
            return YES;
        }
        _stillRequested = now;
        __weak CHCaptureStream *weakSelf = self;
        [SCScreenshotManager captureSampleBufferWithFilter:_filter configuration:_config
            completionHandler:^(CMSampleBufferRef sample, NSError *error) {
            [weakSelf receiveSnapshot:sample error:error requested:now];
        }];
        return YES;
    }
}

- (int)poll:(CHSample *)sample error:(char *)error capacity:(int)capacity {
    @synchronized (self) {
        if (_failure || _closed) {
            snprintf(error, capacity, "%s", (_failure ?: @"closed").UTF8String);
            return -1;
        }
        if (!_running || !_latest) return 0;
        *sample = _info;
        sample->buffer = CFBridgingRetain(_latest);
        return 1;
    }
}

- (void)close {
    SCStream *stream;
    BOOL running;
    @synchronized (self) {
        _closed = YES;
        stream = _stream;
        running = _running;
        _running = NO;
        _stream = nil;
        _filter = nil;
        _config = nil;
        _latest = nil;
    }
    [stream removeStreamOutput:self type:SCStreamOutputTypeScreen error:NULL];
    // A pending start completion is responsible for stopping its own stream.
    if (running) [stream stopCaptureWithCompletionHandler:nil];
}
@end

bool ch_supported(void) {
    if (@available(macOS 14.0, *)) return true;
    return false;
}

double ch_now(void) {
    return CMTimeGetSeconds(CMClockGetTime(CMClockGetHostTimeClock()));
}

void *ch_open(int32_t pid, uint32_t id, int x, int y, int w, int h, int pw, int ph) {
    @autoreleasepool {
        if (@available(macOS 14.0, *)) {
            if (!CGPreflightScreenCaptureAccess()) return NULL;
            CHCaptureStream *owner = [CHCaptureStream new];
            [owner start:pid target:id bounds:CGRectMake(x, y, w, h) size:CGSizeMake(pw, ph)];
            return (__bridge_retained void *)owner;
        }
        return NULL;
    }
}

bool ch_refresh(void *stream) {
    @autoreleasepool {
        if (@available(macOS 14.0, *)) return [(__bridge CHCaptureStream *)stream refresh];
        return false;
    }
}

int ch_poll(void *stream, CHSample *sample, char *error, int capacity) {
    @autoreleasepool {
        if (@available(macOS 14.0, *)) {
            return [(__bridge CHCaptureStream *)stream poll:sample error:error capacity:capacity];
        }
        return -1;
    }
}

bool ch_copy(CHSample sample, unsigned char *rgba, int width, int height) {
    CVPixelBufferRef buffer = (CVPixelBufferRef)sample.buffer;
    if (!buffer || !rgba || width <= 0 || height <= 0 ||
        CVPixelBufferLockBaseAddress(buffer, kCVPixelBufferLock_ReadOnly) != kCVReturnSuccess) return false;
    const unsigned char *base = CVPixelBufferGetBaseAddress(buffer);
    size_t stride = CVPixelBufferGetBytesPerRow(buffer);
    bool valid = base && stride >= CVPixelBufferGetWidth(buffer) * 4 &&
        sample.x >= 0 && sample.y >= 0 && (size_t)sample.x + width <= CVPixelBufferGetWidth(buffer) &&
        (size_t)sample.y + height <= CVPixelBufferGetHeight(buffer);
    if (valid) {
        // Copy straight into the bot's packed RGBA image, including any
        // Retina padding in the source stride but never in the destination.
        for (int y = 0; y < height; y++) {
            const unsigned char *src = base + (sample.y + y) * stride + sample.x * 4;
            unsigned char *dst = rgba + y * width * 4;
            for (int x = 0; x < width; x++, src += 4, dst += 4) {
                dst[0] = src[2]; dst[1] = src[1]; dst[2] = src[0]; dst[3] = 255;
            }
        }
    }
    CVPixelBufferUnlockBaseAddress(buffer, kCVPixelBufferLock_ReadOnly);
    return valid;
}

void ch_release(CHSample sample) {
    CFRelease(sample.buffer);
}

void ch_close(void *stream) {
    @autoreleasepool {
        if (@available(macOS 14.0, *)) {
            CHCaptureStream *owner = (__bridge_transfer CHCaptureStream *)stream;
            [owner close];
        }
    }
}
