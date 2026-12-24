// A game controller for the tests, made in the kernel through uinput, as a USB or Bluetooth controller is: Android finds
// it, reads it with its own key layout (Generic.kl), and sends its buttons, sticks, d-pad and triggers to the app in front
// as it would a real one's. The shell may open /dev/uinput (its group uhid has it), so no root is needed.
//
//   pad STEP...
//
// Each step: a button (a b x y l1 r1 l2 r2 select start l3 r3 up down left right) and 1 or 0 for down or up; an axis (lx
// ly rx ry: -1 to 1; hx hy, the d-pad as a hat: -1, 0 or 1; lt rt: 0 to 1) and its value; wait and milliseconds; or busy
// and a number of reports of a second device, made with the controller where a step asks for it, which keep Android's
// input reader busy as a phone under load is: what the controller sends right after them waits to be read, and its last
// report can go unread with it as it goes. Each button or axis step is one report of the controller's. The controller is
// made before the first step, and goes after the last. It prints what it does, for the test's log.
#include <fcntl.h>
#include <linux/uinput.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/ioctl.h>
#include <time.h>
#include <unistd.h>

// The buttons by their names in the tests, and the kernel's codes, which Generic.kl turns into Android's keys.
static const struct {
    const char* name;
    int code;
} kButtons[] = {
    {"a", BTN_A}, {"b", BTN_B}, {"x", BTN_X}, {"y", BTN_Y}, {"l1", BTN_TL}, {"r1", BTN_TR}, {"l2", BTN_TL2}, {"r2", BTN_TR2},
    {"select", BTN_SELECT}, {"start", BTN_START}, {"l3", BTN_THUMBL}, {"r3", BTN_THUMBR},
    {"up", BTN_DPAD_UP}, {"down", BTN_DPAD_DOWN}, {"left", BTN_DPAD_LEFT}, {"right", BTN_DPAD_RIGHT},
};

// The axes, their codes and their ranges: sticks as a USB controller reports them, the hat from -1 to 1, triggers as gas
// and brake (Generic.kl's names for the axes 0x09 and 0x0a).
static const struct {
    const char* name;
    int code, min, max;
} kAxes[] = {
    {"lx", ABS_X, -32768, 32767}, {"ly", ABS_Y, -32768, 32767}, {"rx", ABS_Z, -32768, 32767}, {"ry", ABS_RZ, -32768, 32767},
    {"hx", ABS_HAT0X, -1, 1}, {"hy", ABS_HAT0Y, -1, 1}, {"lt", ABS_BRAKE, 0, 255}, {"rt", ABS_GAS, 0, 255},
};

#define COUNT(a) (sizeof(a) / sizeof(a[0]))

// One input event to the controller.
static void emit(int fd, int type, int code, int value) {
    struct input_event e;
    memset(&e, 0, sizeof e);
    e.type = type;
    e.code = code;
    e.value = value;
    if (write(fd, &e, sizeof e) != sizeof e) perror("pad: write");
}

// The second device for busy: a button of its own, which no layout of Android's makes a key of, and scan codes, which go
// no further than Android's input reader.
static int make_busy(void) {
    int fd = open("/dev/uinput", O_WRONLY | O_NONBLOCK);
    if (fd < 0) return -1;
    ioctl(fd, UI_SET_EVBIT, EV_KEY);
    ioctl(fd, UI_SET_KEYBIT, BTN_C);
    ioctl(fd, UI_SET_EVBIT, EV_MSC);
    ioctl(fd, UI_SET_MSCBIT, MSC_SCAN);
    struct uinput_user_dev dev;
    memset(&dev, 0, sizeof dev);
    snprintf(dev.name, UINPUT_MAX_NAME_SIZE, "arm32on64 test busy device");
    dev.id.bustype = BUS_USB;
    dev.id.vendor = 0x0a32;
    dev.id.product = 0x0065;
    dev.id.version = 1;
    if (write(fd, &dev, sizeof dev) != sizeof dev || ioctl(fd, UI_DEV_CREATE) < 0) {
        perror("pad: making the busy device");
        close(fd);
        return -1;
    }
    return fd;
}

static void sleep_ms(long ms) {
    struct timespec ts = {ms / 1000, (ms % 1000) * 1000000};
    nanosleep(&ts, NULL);
}

int main(int argc, char** argv) {
    int fd = open("/dev/uinput", O_WRONLY | O_NONBLOCK);
    if (fd < 0) {
        perror("pad: /dev/uinput");
        return 1;
    }
    ioctl(fd, UI_SET_EVBIT, EV_KEY);
    for (size_t i = 0; i < COUNT(kButtons); i++) ioctl(fd, UI_SET_KEYBIT, kButtons[i].code);
    ioctl(fd, UI_SET_EVBIT, EV_ABS);
    struct uinput_user_dev dev;
    memset(&dev, 0, sizeof dev);
    // A name of its own, which the test finds in what Android says of its devices.
    snprintf(dev.name, UINPUT_MAX_NAME_SIZE, "arm32on64 test controller");
    dev.id.bustype = BUS_USB;
    // Numbers that no key layout of Android's names, so that its generic one is taken.
    dev.id.vendor = 0x0a32;
    dev.id.product = 0x0064;
    dev.id.version = 1;
    for (size_t i = 0; i < COUNT(kAxes); i++) {
        ioctl(fd, UI_SET_ABSBIT, kAxes[i].code);
        dev.absmin[kAxes[i].code] = kAxes[i].min;
        dev.absmax[kAxes[i].code] = kAxes[i].max;
    }
    if (write(fd, &dev, sizeof dev) != sizeof dev || ioctl(fd, UI_DEV_CREATE) < 0) {
        perror("pad: making the controller");
        return 1;
    }
    // The second device with the controller, where a step asks for it: Android takes as long to find it.
    int busy = -1;
    for (int i = 1; i < argc && busy < 0; i++) {
        if (strncmp(argv[i], "busy ", 5) == 0) busy = make_busy();
    }
    printf("pad: made\n");
    fflush(stdout);
    for (int i = 1; i < argc; i++) {
        char name[16];
        double value;
        if (sscanf(argv[i], "%15s %lf", name, &value) != 2) {
            fprintf(stderr, "pad: a step is a name and a value: %s\n", argv[i]);
            continue;
        }
        if (strcmp(name, "wait") == 0) {
            sleep_ms((long)value);
            continue;
        }
        if (strcmp(name, "busy") == 0) {
            // Two scan codes in turn, each a report of its own, as fast as they go.
            for (long k = 0; k < (long)value && busy >= 0; k++) {
                emit(busy, EV_MSC, MSC_SCAN, 0x90003 + (int)(k & 1));
                emit(busy, EV_SYN, SYN_REPORT, 0);
            }
            printf("pad: %s\n", argv[i]);
            fflush(stdout);
            continue;
        }
        int done = 0;
        for (size_t b = 0; b < COUNT(kButtons) && !done; b++) {
            if (strcmp(name, kButtons[b].name) == 0) {
                emit(fd, EV_KEY, kButtons[b].code, value != 0);
                done = 1;
            }
        }
        for (size_t a = 0; a < COUNT(kAxes) && !done; a++) {
            if (strcmp(name, kAxes[a].name) == 0) {
                // From -1..1 (0..1 for a trigger) to the axis's own range.
                double lo = kAxes[a].min, hi = kAxes[a].max;
                double v = kAxes[a].min < 0 ? (value + 1) / 2 * (hi - lo) + lo : value * hi;
                emit(fd, EV_ABS, kAxes[a].code, (int)(v < 0 ? v - 0.5 : v + 0.5));
                done = 1;
            }
        }
        if (!done) {
            fprintf(stderr, "pad: no button or axis is named %s\n", name);
            continue;
        }
        emit(fd, EV_SYN, SYN_REPORT, 0);
        printf("pad: %s\n", argv[i]);
        fflush(stdout);
    }
    ioctl(fd, UI_DEV_DESTROY);
    close(fd);
    // The second device after the controller, so that the reader is still busy as the controller goes.
    if (busy >= 0) {
        ioctl(busy, UI_DEV_DESTROY);
        close(busy);
    }
    printf("pad: gone\n");
    return 0;
}
