#include <assert.h>
#include "motion.h"
#include <stdio.h>

static int coast(Axis *a,double t,double pixels,double smooth,int hz) {
    int total=0;
    for(int i=1;i<=2*hz;i++){
        int delta=scrollStep(a,0,t+(double)i/hz,pixels,smooth);
        assert(delta*pixels>=0);
        total+=delta;
    }
    assert(!a->velocity&&!a->fraction);
    return total;
}

static int burst(double interval,double smooth,int hz,int *during) {
    Axis a={0};
    int total=0;
    double t=1;
    for(int i=0;i<6;i++){
        total+=scrollStep(&a,1,t,44,smooth);
        if(i==5)break;
        for(int j=1;j<interval*hz;j++)
            total+=scrollStep(&a,0,t+(double)j/hz,44,smooth);
        t+=interval;
    }
    if(during)*during=total;
    return total+coast(&a,t,44,smooth,hz);
}

int main(void) {
    for(int percent=0;percent<=100;percent++){
        double smooth=percent/100.;
        for(int unit=5;unit<=150;unit+=5){
            Axis a={0};
            int first=scrollStep(&a,1,1,unit,smooth);
            assert(first>0 && first<=unit);
            assert(first+coast(&a,1,unit,smooth,120)==unit);
            assert(scrollStep(&a,1,4,-unit,smooth)==-first);
            assert(-first+coast(&a,4,-unit,smooth,60)==-unit);
        }
    }
    Axis a={0};
    int first=scrollStep(&a,1,1,44,.6);
    scrollStep(&a,1,1.02,44,.6);
    assert(a.velocity>1);
    assert(scrollStep(&a,-1,1.03,44,.6)==-first);
    assert(coast(&a,1.03,-44,.6,120)==first-44);
    assert(burst(.02,0,120,NULL)==264);
    int during;
    int slow=burst(.65,.6,120,NULL),fast=burst(.02,.6,120,&during);
    assert(slow==264 && during>303 && fast-during==256);
    assert(burst(.02,1,120,NULL)>fast && burst(.02,.25,120,NULL)<fast);
    assert(burst(.02,.6,60,NULL)==fast && burst(.02,.6,144,NULL)==fast);
    printf("6 notches at 44 px, 60%% smoothness: slow %d px, fast %d px (%d before release)\n",slow,fast,during);
    assert(finishGesture((Gesture){3,2,4})==-1);
    assert(finishGesture((Gesture){3,-64,5})==1);
    assert(finishGesture((Gesture){3,70,5})==2);
    assert(finishGesture((Gesture){3,3,-80})==5);
    assert(finishGesture((Gesture){3,7,58})==6);
    assert(macKey(4)==0 && macKey(40)==36 && macKey(57)==57);
    assert(macKey(82)==126 && macKey(227)==55 && macKey(224)==59);
    assert(macKey(1)==-1 && macKey(255)==-1);
    puts("TwinFlow motion, gestures and key mapping OK");
}
