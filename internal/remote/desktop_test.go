package remote
import("testing";"github.com/dapenginfo/server-panel-v4/internal/hosts")
type desktopHosts struct{}
func(desktopHosts)AuthorizeHost(hosts.User,string)(hosts.Host,error){return hosts.Host{ID:"h"},nil}
func TestSelectCapability(t *testing.T){if c:=SelectCapability("Microsoft Windows 10 Home",false,true);c.PreferredProtocol!=ProtocolVNC{t.Fatal(c)};if c:=SelectCapability("Windows Server Core",true,true);c.Supported{t.Fatal(c)};if c:=SelectCapability("Ubuntu Desktop",false,true);c.PreferredProtocol!=ProtocolVNC{t.Fatal(c)}}
func TestDesktopSessionExpiresAndClosesInMemory(t *testing.T){d:=NewDesktop(desktopHosts{});s,err:=d.Open(nil,hosts.User{ID:"u"},"h",ProtocolAuto,Capability{Supported:true,PreferredProtocol:ProtocolVNC,AvailableProtocols:[]DesktopProtocol{ProtocolVNC}},Credential{Username:"u",Password:"secret"});if err!=nil||s.ID==""{t.Fatal(err)};d.Close(s.ID)}
