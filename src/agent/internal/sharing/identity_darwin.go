package sharing

import (
 "fmt"
 "os"
 "syscall"
)
func safeRead(r *os.Root,n string)(*os.File,error){return r.OpenFile(n,os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK,0)}
func singleLink(_ *os.File,st os.FileInfo)bool{ s,ok:=st.Sys().(*syscall.Stat_t);return ok&&s.Nlink==1 }
func identity(d *os.Root)(string,error){
 info,e:=d.Stat(".");if e!=nil{return "",ErrPath}
 st,ok:=info.Sys().(*syscall.Stat_t);if !ok{return "",ErrPath}
 return fmt.Sprintf("%d:%d:%d:%d",st.Dev,st.Ino,st.Birthtimespec.Sec,st.Birthtimespec.Nsec),nil
}
