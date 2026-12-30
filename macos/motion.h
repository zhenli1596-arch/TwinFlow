#pragma once
#include <math.h>
#include <stdbool.h>
// Signed speed in units of a single wheel notch. Each notch adds speed
// to the same motion that coasts between reports. Integrate analytically
// so splitting a time interval into multiple timer ticks preserves distance.
typedef struct { double velocity, last, fraction; } Axis;
static double glide(double v,double smooth) {
    double fast=fmax(0,fabs(v)-1);
    // A single notch never reaches this range. Closely spaced notches
    // accumulate enough speed to pick up additional gain smoothly.
    double burst=fmax(0,fabs(v)-1.5);
    double extra=2*fast*fast/(fast+2)+3*burst*burst/(burst+1);
    return v+copysign(smooth*extra,v);
}
static double scrollTau(double smooth){return .012+.098*smooth;}
static double scrollLead(double unit,double smooth){return fmax(1,round(unit*exp(-smooth*3)));}
// Keep 120 Hz through the fast part. In the linear tail, solve the same
// exponential for the first tick that could round to a nonzero pixel.
// Always schedule the final tick that clears the axis at the 0.01 cutoff.
static int coastTicks(const Axis *a,double pixels,double smooth){
    double speed=fabs(a->velocity);
    if(speed>1||smooth<=0)return 1;
    double unit=round(fabs(pixels));
    double remaining=speed*(unit-scrollLead(unit,smooth));
    if(remaining<=.01)return 1;
    double needed=.5-(a->velocity<0?-a->fraction:a->fraction);
    double seconds=scrollTau(smooth)*log(remaining/fmax(.01,remaining-needed));
    return (int)fmax(1,ceil(seconds*120-1e-8));
}
static int scrollStep(Axis *a,int steps,double now,double pixels,double smooth) {
    if(!steps&&!a->velocity)return 0;
    double input=pixels<0?-(double)steps:steps;
    double unit=round(fabs(pixels));
    if(smooth<=0){
        *a=(Axis){0};
        return (int)fmax(-2400,fmin(2400,unit*input));
    }
    if(input*a->velocity<0)*a=(Axis){0};

    // Respond to the first notch immediately. The rest of its distance
    // comes from integrating the decay. Faster turns extend the same glide.
    double tau=scrollTau(smooth);
    double lead=scrollLead(unit,smooth);
    double v=a->velocity;
    double next=v*exp(-fmax(0,now-a->last)/tau);
    if(fabs(next)*(unit-lead)<.01)next=0;
    double distance=a->fraction+(unit-lead)*(glide(v,smooth)-glide(next,smooth));
    double limit=fmin(16,2400/(unit*(1+2*smooth)));
    a->velocity=fmax(-limit,fmin(limit,next+input));
    a->last=now;
    // Give a fast burst more distance while the wheel is moving. Round the
    // extra pixels separately so they do not alter the coast's remainder.
    double burst=fmax(0,fabs(a->velocity)-2);
    double extra=round(input*unit*smooth*burst/(burst+1));
    distance+=input*lead+extra;
    int n=(int)lround(fmax(-2400,fmin(2400,distance)));
    a->fraction=a->velocity&&fabs(distance)<2400?distance-n:0;
    return n;
}
typedef struct { int action; double x,y; } Gesture;
static int finishGesture(Gesture g) {
    if(g.action!=3) return g.action;
    if(fmax(fabs(g.x),fabs(g.y))<32) return -1;
    if(fabs(g.x)>fabs(g.y)) return g.x<0?1:2;
    return g.y<0?5:6;
}
// USB keyboard usages to the corresponding Apple virtual key codes.
static int macKey(int k) {
    static const int codes[]={
        -1,-1,-1,-1,0,11,8,2,14,3,5,4,34,38,40,37,46,45,31,35,12,15,1,17,32,9,13,7,16,6,
        18,19,20,21,23,22,26,28,25,29,36,53,51,48,49,27,24,33,30,42,-1,41,39,50,43,47,44,57,
        122,120,99,118,96,97,98,100,101,109,103,111,105,107,113,114,115,116,117,119,121,124,123,125,126,
        71,75,67,78,69,76,83,84,85,86,87,88,89,91,92,82,65,10,110
    };
    static const int mods[]={59,56,58,55,62,60,61,54};
    if(k>=224&&k<232) return mods[k-224];
    return k>=0&&k<(int)(sizeof codes/sizeof *codes)?codes[k]:-1;
}
