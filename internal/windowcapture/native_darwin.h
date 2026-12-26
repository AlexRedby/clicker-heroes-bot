#include <stdbool.h>
#include <stdint.h>

// Each successful poll pins a single immutable sample until ch_release.
typedef struct {
    const void *buffer;
    uint64_t sequence;
    double source, arrived;
    int x, y;
} CHSample;

bool ch_supported(void);
double ch_now(void);
// A nonzero pid selects a window. With pid zero, id is a display ID.
void *ch_open(int32_t pid, uint32_t id, int x, int y, int w, int h, int pw, int ph);
int ch_poll(void *stream, CHSample *sample, char *error, int capacity);
bool ch_refresh(void *stream);
bool ch_copy(CHSample sample, unsigned char *rgba, int width, int height);
void ch_release(CHSample sample);
void ch_close(void *stream);
