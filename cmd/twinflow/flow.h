#pragma once
#include <stdint.h>
void runApp(void);
void statusText(int id,const char *text);
int deliver(int id,int op,uint64_t data);
void clipStatus(int id,int enabled,int checked,const char *message);
long clipVersion(void);
int clipboardIdle(void);
int clipRead(void **data,int *size);
int clipWrite(int kind,void *data,int size);
void promptPair(int id,int token,const char *text);
int testInput(void);
int testPasteboard(void);
int showUpdate(const char *text,int confirm);
void finishUpdate(void);
void enqueueUI(void);
void lightLockedDisplay(void);
int acceptLockInput(void);
int inputReleased(void);
void controlClock(int milliseconds);
int gameFrontPID(void);
char *gameBundlePath(int pid, int *category);
int gameWindowCoversScreen(int pid);
void sharingEnded(int id,const char *msg);
int connectScreen(int id,int peer,const char *name,const char *adapter);
void disconnectScreen(int id);
void nearbyMenu(int id,const char *list);
void localDisplay(int *w,int *h,int *gain,int *mask);

typedef struct {
    double x, y, width, height;
    double labelWidth, labelHeight;
    double automaticInches, manualInches;
} LayoutScreen;

typedef struct {
    LayoutScreen screens[2];
    int count, joins;
    struct LayoutTile { double x,y,width,height; int peer,number; } tiles[64];
    struct LayoutLine { double fromX,fromY,toX,toY; } lines[256];
    int canCalibrate, physical, overlap;
} LayoutPreview;
