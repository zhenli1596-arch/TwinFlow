// stdin is a private pipe from the unprivileged receiver. No network sockets.
#include <pqrs/karabiner/driverkit/virtual_hid_device_driver.hpp>
#include <pqrs/karabiner/driverkit/virtual_hid_device_service.hpp>
#include <pqrs/osx/autorelease_pool.hpp>
#include <poll.h>
#include <spawn.h>
#include <sys/wait.h>
#include <unistd.h>
#include <array>
#include <atomic>
#include <iostream>
#include <thread>

namespace dk = pqrs::karabiner::driverkit;
namespace hid = dk::virtual_hid_device_driver::hid_report;
using namespace std::chrono_literals;
using Packet = std::array<uint8_t, 9>;
constexpr char daemonPath[] = "/Library/Application Support/org.pqrs/Karabiner-DriverKit-VirtualHIDDevice/Applications/Karabiner-VirtualHIDDevice-Daemon.app/Contents/MacOS/Karabiner-VirtualHIDDevice-Daemon";
static volatile sig_atomic_t stopping;

template<class Send>
bool convert(const Packet& p, Send send) {
  if (p[0]==4 && p[2]==0) {
    hid::keyboard_input r;
    r.modifiers.insert(static_cast<hid::modifier>(p[1]));
    for(int j=3;j<9;j++){
      if(p[j]>115) return false;
      if(p[j]>=4) r.keys.insert(p[j]);
    }
    send(r);
    return true;
  }
  if(p[0]!=3 || p[1]>31 || p[8]!=0) return false;
  hid::pointing_input r;
  for(int b=0;b<5;b++) if(p[1]&(1<<b)) r.buttons.insert(b+1);
  int x=int16_t(p[2]|(p[3]<<8)), y=int16_t(p[4]|(p[5]<<8));
  // Karabiner uses signed 8-bit axes. Split long movements without
  // repeating scroll deltas or changing total displacement.
  int count=std::max(1,(std::max(abs(x),abs(y))+126)/127);
  r.vertical_wheel=p[6];r.horizontal_wheel=p[7];
  for(int i=count;i>0;i--){
    int dx=x/i,dy=y/i;
    x-=dx;y-=dy;
    r.x=dx;r.y=dy;
    send(r);
    r.vertical_wheel=r.horizontal_wheel=0;
  }
  return true;
}

int test() {
  int x=0,y=0,w=0,h=0,k=0;
  auto check=[&](auto r){
    if constexpr(std::is_same_v<decltype(r),hid::pointing_input>){
      x+=int8_t(r.x);y+=int8_t(r.y);w+=int8_t(r.vertical_wheel);h+=int8_t(r.horizontal_wheel);
      if(r.buttons.get_raw_value()!=17) abort();
    }else if(r.modifiers.get_raw_value()==9 && r.keys.exists(6)) k++;
  };
  if(!convert({3,17,255,127,0,128,255,2,0},check) ||
     !convert({4,9,0,6},check) || convert({42},check) ||
     x!=32767||y!=-32768||w!=-1||h!=2||k!=1) return 1;
  std::cout<<"Karabiner report conversion OK\n";
  return 0;
}

struct LocalDaemon {
  pid_t pid=-1;
  bool start(){
    if(access(daemonPath,X_OK)!=0) return false;
    // Do not take ownership of a service launched by another application.
    if(access("/Library/Application Support/org.pqrs/tmp/rootonly/karabiner_virtual_hid_device_service.sock",F_OK)==0) return true;
    posix_spawn_file_actions_t f;
    posix_spawn_file_actions_init(&f);
    posix_spawn_file_actions_addclose(&f,0);
    posix_spawn_file_actions_adddup2(&f,2,1);
    char* args[]={const_cast<char*>(daemonPath),nullptr};
    char* env[]={const_cast<char*>("PATH=/usr/bin:/bin:/usr/sbin:/sbin"),nullptr};
    pid_t child;
    int err=posix_spawn(&child,daemonPath,&f,nullptr,args,env);
    posix_spawn_file_actions_destroy(&f);
    if(err) return false;
    pid=child;
    std::this_thread::sleep_for(500ms);
    return true;
  }
  ~LocalDaemon(){
    if(pid>0 && waitpid(pid,nullptr,WNOHANG)==0){
      kill(pid,SIGTERM);
      waitpid(pid,nullptr,0);
    }
  }
};

int main(int argc,char**argv){
  if(argc==2 && std::string(argv[1])=="--self-test") return test();
  if(argc!=1 || geteuid()!=0 || isatty(0)) return 2;
  for(int sig:{SIGINT,SIGTERM,SIGHUP,SIGPIPE}) signal(sig,[](int){stopping=1;});
  LocalDaemon daemon;
  if(!daemon.start()){std::cerr<<"Karabiner daemon unavailable\n";return 3;}
  pqrs::dispatcher::extra::initialize_shared_dispatcher(pqrs::osx::autorelease_pool::execute_with_autorelease_pool);
  int result=1;
  {
    std::atomic<bool> keyboard=false,mouse=false,failed=false;
    dk::virtual_hid_device_service::client c;
    auto connection=c.connect({
      .warning_reported=[](auto&& message){std::cerr<<message<<"\n";},
      .connected=[&]{
        dk::virtual_hid_device_service::virtual_hid_keyboard_parameters params;
        c.async_virtual_hid_keyboard_initialize(params);
        c.async_virtual_hid_pointing_initialize();
      },
      .closed=[&]{failed=true;},
      .error_occurred=[&](auto&&){failed=true;},
      .driver_version_mismatched=[&](bool mismatch){if(mismatch)failed=true;},
      .virtual_hid_keyboard_ready=[&](bool ready){keyboard=ready;},
      .virtual_hid_pointing_ready=[&](bool ready){mouse=ready;}
    });
    c.async_start();
    for(int i=0;i<150&&!stopping&&!failed&&!(keyboard&&mouse);i++) std::this_thread::sleep_for(100ms);
    if(keyboard&&mouse&&!failed&&!stopping){
      std::cout<<"READY"<<std::endl;
      Packet p{};
      size_t n=0;
      while(!failed && keyboard && mouse && !stopping){
        pollfd fd{0,POLLIN,0};
        int status=poll(&fd,1,100);
        if(status<0) break;
        if(!status) continue;
        ssize_t len=read(0,p.data()+n,p.size()-n);
        if(len<=0){if(len==0&&n==0)result=0;break;}
        n+=len;
        if(n==p.size()){
          if(!convert(p,[&](auto r){c.async_post_report(r);}))break;
          n=0;
        }
      }
      c.async_post_report(hid::keyboard_input{});
      c.async_post_report(hid::pointing_input{});
      std::this_thread::sleep_for(80ms);
    }else std::cerr<<"Karabiner keyboard or mouse not ready\n";
    connection.reset();
  }
  pqrs::dispatcher::extra::terminate_shared_dispatcher();
  return result;
}
