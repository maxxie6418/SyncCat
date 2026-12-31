package sharing

import (
 "context"
 "database/sql"
 "errors"
 "io"
 "os"
 "path/filepath"
 "strings"
 "time"
)

// The private object store is outside every Syncthing folder. A write only
// becomes visible when its immutable object has landed AND the catalog commit
// succeeds. Version ids also protect late deletes and same-size overwrites.
func(s *Service) used(space string)(int64,error){
 var n int64
 if s.db.QueryRow("SELECT COALESCE(SUM(size),0) FROM files WHERE space=? AND deleted=0",space).Scan(&n)!=nil{return 0,ErrStore}
 return n,nil
}
func(s *Service) entries(space string,trash bool)([]Entry,error){
 query:="SELECT path,version,size,modified,deleted FROM files WHERE space=? AND deleted=0 ORDER BY path"
 args:=[]any{space}
 if trash{query="SELECT path,version,size,modified,deleted FROM files WHERE space=? AND deleted>? ORDER BY deleted DESC";args=append(args,s.now().Add(-retention).UnixMilli())}
 rows,e:=s.db.Query(query,args...);if e!=nil{return nil,ErrStore}
 defer rows.Close()
 result:=[]Entry{}
 for rows.Next(){
  var v Entry
  if e=rows.Scan(&v.Path,&v.Version,&v.Size,&v.Modified,&v.Deleted);e!=nil{return nil,ErrStore}
  result=append(result,v)
 }
 if rows.Err()!=nil{return nil,ErrStore}
 return result,nil
}
func(s *Service) active(space,name string)(Entry,error){
 var f Entry
 if !ValidPath(name){return f,ErrPath}
 e:=s.db.QueryRow("SELECT path,version,size,modified FROM files WHERE space=? AND path=? AND deleted=0",space,name).Scan(&f.Path,&f.Version,&f.Size,&f.Modified)
 if errors.Is(e,sql.ErrNoRows){return f,nil}
 if e!=nil{return Entry{},ErrStore}
 return f,nil
}

func(s *Service) object(version string)string{return filepath.Join(s.dir,"objects",version)}
func(s *Service) get(space,name,version string)(*os.File,Entry,error){
 v,e:=s.active(space,name)
 if e!=nil||v.Version==""||version!=""&&v.Version!=version||!ValidPath(v.Version)||strings.Contains(v.Version,"/"){return nil,Entry{},ErrConflict}
 f,e:=os.Open(s.object(v.Version));if e!=nil{return nil,Entry{},ErrStore}
 st,e:=f.Stat()
 if e!=nil||!st.Mode().IsRegular()||st.Size()!=v.Size{f.Close();return nil,Entry{},ErrStore}
 return f,v,nil
}

// Reject file/directory collisions and case aliases even on a case-sensitive
// server. The same manifest must be representable in Explorer.
func(s *Service)checkWrite(p policy,name,previous string,size int64)error{
 if !ValidPath(name)||size<0{return ErrPath}
 used,e:=s.used(p.Space);if e!=nil{return e}
 old,e:=s.active(p.Space,name);if e!=nil{return e}
 if old.Version!=previous{return ErrConflict}
 if used>p.Limit||size>p.Limit-used+old.Size{return ErrQuota}
 if previous!=""{return nil}
 rows,e:=s.db.Query("SELECT path FROM files WHERE space=? AND deleted=0",p.Space)
 if e!=nil{return ErrStore}
 defer rows.Close()
 lower:=strings.ToLower(name)
 for rows.Next(){
  var other string
  if rows.Scan(&other)!=nil{return ErrStore}
  other=strings.ToLower(other)
  if other==lower||strings.HasPrefix(other,lower+"/")||strings.HasPrefix(lower,other+"/"){return ErrConflict}
 }
 if rows.Err()!=nil{return ErrStore}
 return nil
}

func(s *Service) put(ctx context.Context,who actor,name,previous string,size int64,body io.Reader,source string)(Entry,error){
 s.mu.Lock()
 p,e:=s.actorPolicy(ctx,who,true)
 if e==nil{e=s.checkWrite(p,name,previous,size)}
 s.mu.Unlock()
 if e!=nil{return Entry{},e}
 tmp,e:=os.CreateTemp(s.dir,".upload-*");if e!=nil{return Entry{},ErrStore}
 defer os.Remove(tmp.Name())
 copied,e:=io.Copy(tmp,io.LimitReader(body,size+1))
 if e==nil&&copied==size{e=tmp.Sync()}
 closeErr:=tmp.Close()
 if e!=nil||copied!=size||closeErr!=nil||ctx.Err()!=nil{return Entry{},ErrStore}

 s.mu.Lock()
 defer s.mu.Unlock()
 // Never hold the policy lock while receiving an untrusted request body.
 p,e=s.actorPolicy(ctx,who,true)
 if e!=nil{return Entry{},e}
 if source!=""{
  root,rel,e:=s.ordinary(ctx,p,source)
  if e!=nil{return Entry{},ErrDenied}
  current,info,e:=regular(root,rel)
  root.Close()
  if e!=nil{return Entry{},ErrDenied}
  current.Close()
  original,e:=body.(*os.File).Stat()
  if e!=nil||!os.SameFile(original,info)||info.Size()!=size{return Entry{},ErrChanged}
 }
 if e=s.checkWrite(p,name,previous,size);e!=nil{return Entry{},e}
 v:=Entry{Path:name,Version:randomID(),Size:size,Modified:s.now().UnixMilli()}
 if os.Rename(tmp.Name(),s.object(v.Version))!=nil{return Entry{},ErrStore}
 if previous==""{
  _,e=s.db.Exec("INSERT INTO files(space,path,version,size,modified) VALUES(?,?,?,?,?)",p.Space,name,v.Version,size,v.Modified)
 }else{
  _,e=s.db.Exec("UPDATE files SET version=?,size=?,modified=? WHERE version=? AND space=? AND deleted=0",v.Version,size,v.Modified,previous,p.Space)
 }
 if e!=nil{_=os.Remove(s.object(v.Version));return Entry{},ErrStore}
 if previous!=""{_=os.Remove(s.object(previous))}
 return v,nil
}

func(s *Service) remove(space,name,version string)error{
 v,e:=s.active(space,name)
 if e!=nil||version==""||v.Version!=version{return ErrConflict}
 _,e=s.db.Exec("UPDATE files SET deleted=? WHERE version=? AND space=? AND deleted=0",s.now().UnixMilli(),version,space)
 if e!=nil{return ErrStore}
 return nil
}

func(s *Service) recycle(p policy,c Command)error{
 if c.Op=="empty"{
  entries,e:=s.entries(p.Space,true)
  if e!=nil{return e}
  if _,e=s.db.Exec("DELETE FROM files WHERE space=? AND deleted>0",p.Space);e!=nil{return ErrStore}
  for _,f:=range entries{_=os.Remove(s.object(f.Version))}
  return nil
 }
 if !ValidPath(c.Version)||strings.Contains(c.Version,"/"){return ErrPath}
 var v Entry
 e:=s.db.QueryRow("SELECT path,size,deleted FROM files WHERE space=? AND version=? AND deleted>0",p.Space,c.Version).Scan(&v.Path,&v.Size,&v.Deleted)
 if e!=nil||v.Deleted<=s.now().Add(-retention).UnixMilli(){return ErrChanged}
 if c.Op=="purge"{
  if _,e=s.db.Exec("DELETE FROM files WHERE space=? AND version=? AND deleted>0",p.Space,c.Version);e!=nil{return ErrStore}
  _=os.Remove(s.object(c.Version))
  return nil
 }
 if e=s.checkWrite(p,v.Path,"",v.Size);e!=nil{return e}
 // A restore is a new revision. A stale device delete for the pre-trash
 // revision must not be able to remove this file a second time.
 next:=randomID()
 if os.Link(s.object(c.Version),s.object(next))!=nil{return ErrStore}
 _,e=s.db.Exec("UPDATE files SET deleted=0,version=?,modified=? WHERE space=? AND version=? AND deleted>0",next,s.now().UnixMilli(),p.Space,c.Version)
 if e!=nil{_=os.Remove(s.object(next));return ErrStore}
 _=os.Remove(s.object(c.Version))
 return nil
}

func(s *Service) sweepUploads(){
 items,_:=os.ReadDir(s.dir)
 for _,item:=range items{
  if strings.HasPrefix(item.Name(),".upload-"){
   if info,err:=item.Info();err==nil&&time.Since(info.ModTime())>24*time.Hour{_=os.Remove(filepath.Join(s.dir,item.Name()))}
  }
 }
}
