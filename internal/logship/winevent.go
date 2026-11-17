package logship

import (
	"bytes"
	"encoding/xml"
	"io"
	"strconv"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// WinChannels are the event log channels read on Windows and the event IDs
// wanted from each.
var WinChannels = []struct {
	Name string
	IDs  []int
}{
	{"Security", []int{4624, 4625, 4720, 4722, 4724, 4725, 4726, 4732, 4733, 4698, 1102}},
	{"System", []int{7045, 104}},
	{"Application", []int{11707, 11724}},
}

// WinQuery is the XPath for a channel's wanted events after a record ID.
func WinQuery(ids []int, after int64) string {
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		parts = append(parts, "EventID="+strconv.Itoa(id))
	}
	return "*[System[(" + strings.Join(parts, " or ") + ") and EventRecordID>" + strconv.FormatInt(after, 10) + "]]"
}

type winData struct {
	Name  string `xml:"Name,attr"`
	Value string `xml:",chardata"`
}

type winEvent struct {
	System struct {
		Provider struct {
			Name string `xml:"Name,attr"`
		} `xml:"Provider"`
		EventID     int `xml:"EventID"`
		TimeCreated struct {
			SystemTime string `xml:"SystemTime,attr"`
		} `xml:"TimeCreated"`
		EventRecordID int64  `xml:"EventRecordID"`
		Channel       string `xml:"Channel"`
	} `xml:"System"`
	EventData struct {
		Data []winData `xml:"Data"`
	} `xml:"EventData"`
	UserData struct {
		Inner []byte `xml:",innerxml"`
	} `xml:"UserData"`
}

// WinRecord is one parsed event with its record ID and time text.
type WinRecord struct {
	RecordID int64
	Time     string
	Event    protocol.LogEvent
	Wanted   bool
}

func (e winEvent) data() map[string]string {
	out := map[string]string{}
	for index, item := range e.EventData.Data {
		name := item.Name
		if name == "" {
			name = "Data" + strconv.Itoa(index)
		}
		out[name] = strings.TrimSpace(item.Value)
	}
	if len(e.UserData.Inner) > 0 {
		decoder := xml.NewDecoder(bytes.NewReader(e.UserData.Inner))
		var current string
		for {
			token, err := decoder.Token()
			if err != nil {
				break
			}
			switch value := token.(type) {
			case xml.StartElement:
				current = value.Name.Local
			case xml.CharData:
				if text := strings.TrimSpace(string(value)); text != "" && current != "" {
					out[current] = text
				}
			case xml.EndElement:
				current = ""
			}
		}
	}
	return out
}

func present(value string) string {
	if value == "-" {
		return ""
	}
	return value
}

func account(domain, name string) string {
	name, domain = present(name), present(domain)
	if name == "" {
		return ""
	}
	if domain == "" || strings.EqualFold(domain, "NT AUTHORITY") {
		return name
	}
	return domain + `\` + name
}

// systemAccount is a machine or service logon nobody performs by hand.
func systemAccount(name string) bool {
	upper := strings.ToUpper(name)
	return name == "" || strings.HasSuffix(name, "$") || upper == "SYSTEM" || upper == "LOCAL SERVICE" || upper == "NETWORK SERVICE" || upper == "ANONYMOUS LOGON" || strings.HasPrefix(upper, "DWM-") || strings.HasPrefix(upper, "UMFD-")
}

var logonTypes = map[string]string{"2": "interactive", "3": "network", "7": "unlock", "8": "network_cleartext", "10": "rdp", "11": "cached"}

// ParseWinEvents reads wevtutil's /f:xml output (a run of <Event> elements).
// Every record is returned so the caller can move its bookmark past it;
// Wanted is false for records that are not audit events (machine logons).
func ParseWinEvents(output string) ([]WinRecord, error) {
	decoder := xml.NewDecoder(strings.NewReader("<Events>" + output + "</Events>"))
	out := []WinRecord{}
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return out, err
		}
		start, ok := token.(xml.StartElement)
		if !ok || start.Name.Local != "Event" {
			continue
		}
		var event winEvent
		if err = decoder.DecodeElement(&event, &start); err != nil {
			return out, err
		}
		record := WinRecord{RecordID: event.System.EventRecordID, Time: event.System.TimeCreated.SystemTime}
		record.Event, record.Wanted = mapWinEvent(event)
		out = append(out, record)
	}
	return out, nil
}

func mapWinEvent(event winEvent) (protocol.LogEvent, bool) {
	data := event.data()
	id := event.System.EventID
	subject := account(data["SubjectDomainName"], data["SubjectUserName"])
	fields := map[string]string{"eventId": strconv.Itoa(id), "channel": event.System.Channel}
	message := "Windows event " + strconv.Itoa(id)
	switch id {
	case 4624, 4625:
		user := account(data["TargetDomainName"], data["TargetUserName"])
		logonType := data["LogonType"]
		if systemAccount(present(data["TargetUserName"])) {
			return protocol.LogEvent{}, false
		}
		if id == 4624 && logonType != "2" && logonType != "10" && logonType != "11" {
			return protocol.LogEvent{}, false
		}
		fields["logonType"], fields["method"] = logonType, logonTypes[logonType]
		if strings.EqualFold(present(data["TargetUserName"]), "administrator") {
			fields["root"] = "true"
		}
		origin := present(data["IpAddress"])
		if origin == "127.0.0.1" || origin == "::1" {
			origin = ""
		}
		if origin == "" {
			origin = present(data["WorkstationName"])
		}
		if id == 4624 {
			return ev(KindLoginSuccess, user, origin, user, success, message+": logon ("+logonTypes[logonType]+")", fields), true
		}
		fields["status"] = present(data["SubStatus"])
		return ev(KindLoginFailure, user, origin, user, failure, message+": failed logon ("+logonTypes[logonType]+")", fields), true
	case 4720:
		return ev(KindAccountCreated, subject, "", account(data["TargetDomainName"], data["TargetUserName"]), success, message+": account created", fields), true
	case 4726:
		return ev(KindAccountDeleted, subject, "", account(data["TargetDomainName"], data["TargetUserName"]), success, message+": account deleted", fields), true
	case 4722, 4724, 4725:
		fields["change"] = map[int]string{4722: "enabled", 4724: "password_reset", 4725: "disabled"}[id]
		return ev(KindAccountChanged, subject, "", account(data["TargetDomainName"], data["TargetUserName"]), success, message+": account "+fields["change"], fields), true
	case 4732, 4733:
		member := present(data["MemberName"])
		if member == "" {
			member = present(data["MemberSid"])
		}
		fields["group"], fields["change"] = data["TargetUserName"], map[int]string{4732: "added", 4733: "removed"}[id]
		return ev(KindGroupChanged, subject, "", member, success, message+": member "+fields["change"]+" ("+data["TargetUserName"]+")", fields), true
	case 4698:
		fields["task"] = data["TaskName"]
		return ev(KindTaskCreated, subject, "", data["TaskName"], success, message+": scheduled task created", fields), true
	case 1102, 104:
		who := account(data["SubjectDomainName"], data["SubjectUserName"])
		channel := data["Channel"]
		if id == 1102 {
			channel = "Security"
		}
		fields["cleared"] = channel
		return ev(KindLogCleared, who, "", channel, success, message+": event log cleared ("+channel+")", fields), true
	case 7045:
		fields["imagePath"], fields["account"] = data["ImagePath"], data["AccountName"]
		return ev(KindServiceInstalled, present(data["AccountName"]), "", data["ServiceName"], success, message+": service installed", fields), true
	case 11707, 11724:
		text := data["Data0"]
		action := "install"
		if id == 11724 {
			action = "remove"
		}
		fields["action"], fields["tool"] = action, "msi"
		product := strings.TrimSpace(strings.TrimPrefix(strings.SplitN(text, " -- ", 2)[0], "Product:"))
		return ev(KindPackageChanged, "", "", product, success, text, fields), true
	}
	return protocol.LogEvent{}, false
}
