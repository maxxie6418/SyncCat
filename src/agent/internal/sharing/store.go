package sharing

import (
 "context"
 "crypto/rand"
 "crypto/sha256"
 "database/sql"
 "encoding/base64"
 "encoding/json"
 "errors"
 "fmt"
 "os"
 "path/filepath"
 "strings"
 "sync"
 "time"

 _ "modernc.org/sqlite"
)

const (
 MB int64=1_000_000
 DefaultLimit int64=100*MB
 retention=30*24*time.Hour
)

// Root revalidates the local configuration every time, including after an
// unshare or removal. DirectoryVersion reads an indexed Syncthing version,
// used only to prove the identity of a not-yet-synchronized directory.
type Source struct{
 Root func(context.Context,string)(*os.Root,error)
 DirectoryVersion func(context.Context,string,string) string
}
type Service struct{
 mu sync.Mutex
 db *sql.DB
 dir string
 src Source
 now func()time.Time
 sessions map[string]visitor
 failures map[string]attempt
 restored bool
 passwordSlots chan struct{}
}
type policy struct{
 Space string
 Root string
 Revision int64
 LastRequest string
 Link *link
 AI bool
 Area bool
 Created bool
 Read []Target
 Limit int64
 Clients []client
}
type link struct{
 ID string
 Target Target
 Password []byte
 Expires int64
 Invalid bool
}
type client struct{
 ID,Name,InviteHash,KeyHash string
 Deadline,Bound int64
}
type Event struct{
 At int64 `json:"at"`
 Action string `json:"action"`
 OK bool `json:"ok"`
}
func randomID() string {
 var b [32]byte
 rand.Read(b[:])
 return base64.RawURLEncoding.EncodeToString(b[:])
}
func digest(s string)string{ return fmt.Sprintf("%x",sha256.Sum256([]byte(s))) }

func Open(dir string,src Source)(*Service,error){
 if src.Root==nil{return nil,ErrStore}
 if err:=os.MkdirAll(filepath.Join(dir,"objects"),0700);err!=nil{return nil,ErrStore}
 state,err:=os.OpenRoot(dir);if err!=nil{return nil,ErrStore}
 defer state.Close()
 anchor,err:=identity(state)
 if err!=nil{return nil,ErrStore}
 db,err:=sql.Open("sqlite",filepath.Join(dir,"sharing.db"))
 if err!=nil{return nil,ErrStore}
 db.SetMaxOpenConns(1)
 s:=&Service{db:db,dir:dir,src:src,now:time.Now,sessions:make(map[string]visitor),failures:make(map[string]attempt),passwordSlots:make(chan struct{},4)}
 if err=s.init(anchor);err!=nil{db.Close();return nil,ErrStore}
 return s,nil
}
func(s *Service) Close()error{return s.db.Close()}
func(s *Service) Restored()bool{return s.restored}
func(s *Service) init(anchor string)error{
 if _,e:=s.db.Exec(`
 PRAGMA busy_timeout=3000;
 PRAGMA synchronous=FULL;
 CREATE TABLE IF NOT EXISTS metadata(key TEXT PRIMARY KEY,value TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS rules(space TEXT PRIMARY KEY,link TEXT UNIQUE,body BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS files(space TEXT NOT NULL,path TEXT NOT NULL,version TEXT PRIMARY KEY,size INTEGER NOT NULL,modified INTEGER NOT NULL,deleted INTEGER NOT NULL DEFAULT 0);
 CREATE UNIQUE INDEX IF NOT EXISTS active_path ON files(space,path COLLATE NOCASE) WHERE deleted=0;
 CREATE INDEX IF NOT EXISTS by_space ON files(space,deleted);
 CREATE TABLE IF NOT EXISTS audit(at INTEGER NOT NULL,space TEXT NOT NULL,action TEXT NOT NULL,ok INTEGER NOT NULL);
 CREATE INDEX IF NOT EXISTS by_time ON audit(at);`);e!=nil{return e}
 var id string
 e:=s.db.QueryRow("SELECT value FROM metadata WHERE key='instance'").Scan(&id)
 if errors.Is(e,sql.ErrNoRows){
  _,e=s.db.Exec("INSERT INTO metadata VALUES('instance',?)",anchor)
  return e
 }
 if e!=nil||id==anchor{return e}
 // Copying an archive to another volume must not materialize an old
 // authorization or connect cloudflared. Preserve all work and trash.
 s.restored=true
 if e=os.RemoveAll(filepath.Join(s.dir,"tunnel"));e!=nil{return e}
 tx,e:=s.db.Begin();if e!=nil{return e}
 defer tx.Rollback()
 if _,e=tx.Exec("DELETE FROM rules");e!=nil{return e}
 if _,e=tx.Exec("UPDATE metadata SET value=? WHERE key='instance'",anchor);e!=nil{return e}
 return tx.Commit()
}

func(s *Service) rule(space string)(policy,error){
 p:=policy{Space:space,Limit:DefaultLimit}
 var b []byte
 e:=s.db.QueryRow("SELECT body FROM rules WHERE space=?",space).Scan(&b)
 if errors.Is(e,sql.ErrNoRows){return p,nil}
 if e!=nil||json.Unmarshal(b,&p)!=nil||p.Space!=space||p.Limit<=0{return policy{},ErrStore}
 return p,nil
}
func(s *Service) save(p policy)error{
 var id any
 if p.Link!=nil{id=p.Link.ID}
 b,e:=json.Marshal(p)
 if e!=nil{return ErrStore}
 if _,e=s.db.Exec("INSERT INTO rules(space,link,body) VALUES(?,?,?) ON CONFLICT(space) DO UPDATE SET link=excluded.link,body=excluded.body",p.Space,id,b);e!=nil{return ErrStore}
 return nil
}

func(s *Service) root(ctx context.Context,space string)(*os.Root,string,error){
 if space==""||len(space)>256||strings.ContainsAny(space,"/\\\x00"){return nil,"",ErrDenied}
 r,e:=s.src.Root(ctx,space);if e!=nil||r==nil{return nil,"",ErrDenied}
 id,e:=identity(r)
 if e!=nil{r.Close();return nil,"",ErrPath}
 return r,id,nil
}

func(s *Service) audit(space,op string,ok bool){
 // Only callers' fixed event names, never request bodies, URLs or filenames.
 now:=s.now()
 _,_=s.db.Exec("INSERT INTO audit VALUES(?,?,?,?)",now.UnixMilli(),space,op,ok)
 // Fixed-width events, at most 256 bytes for the space id. The additional
 // count bound limits payload to < 5 MB even before the 30-day cutoff.
 _,_=s.db.Exec("DELETE FROM audit WHERE at<? OR rowid<=COALESCE((SELECT rowid FROM audit ORDER BY rowid DESC LIMIT 1 OFFSET 10000),0)",now.Add(-retention).UnixMilli())
}
func(s *Service) history(space string)[]Event{
 rows,e:=s.db.Query("SELECT at,action,ok FROM audit WHERE space=? ORDER BY rowid DESC LIMIT 30",space)
 if e!=nil{return nil}
 defer rows.Close()
 var events []Event
 for rows.Next(){
  var ev Event
  if rows.Scan(&ev.At,&ev.Action,&ev.OK)==nil{events=append(events,ev)}
 }
 return events
}

func(s *Service) Run(ctx context.Context){
 s.Clean()
 tick:=time.NewTicker(time.Hour)
 defer tick.Stop()
 for{
  select{case <-ctx.Done():return;case <-tick.C:s.Clean()}
 }
}
func(s *Service) Clean(){
 s.mu.Lock()
 defer s.mu.Unlock()
 now:=s.now()
 _,_=s.db.Exec("DELETE FROM files WHERE deleted>0 AND deleted<=?",now.Add(-retention).UnixMilli())
 _,_=s.db.Exec("DELETE FROM audit WHERE at<?",now.Add(-retention).UnixMilli())
 s.expire(now)
 // Files are immutable. Both interrupted uploads and superseded versions
 // become unreferenced; an interrupted clean can safely be retried.
 objects:=filepath.Join(s.dir,"objects")
 items,e:=os.ReadDir(objects)
 if e!=nil{return}
 for _,item:=range items{
  if item.IsDir(){continue}
  var n int
  if e:=s.db.QueryRow("SELECT 1 FROM files WHERE version=?",item.Name()).Scan(&n);errors.Is(e,sql.ErrNoRows){
   _=os.Remove(filepath.Join(objects,item.Name()))
  }
 }
}
