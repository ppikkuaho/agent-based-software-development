package work

import (
	"database/sql"
	"encoding/json"
	"errors"

	"gui2/internal/project"
)

// Contact neither creates work nor constitutes a registered implementation
// wait. Its two physical addresses survive the end of the original turns.
const contactSchema = `
CREATE TABLE IF NOT EXISTS contacts (
 id INTEGER PRIMARY KEY, sender_home TEXT NOT NULL, sender TEXT NOT NULL,
 recipient_home TEXT NOT NULL, recipient TEXT NOT NULL, key TEXT NOT NULL,
 address TEXT NOT NULL, message TEXT NOT NULL, sent TEXT NOT NULL,
 answer TEXT, answered TEXT, UNIQUE(sender_home,sender,key)
);`

type Address struct {
	Job      string `json:",omitempty"`
	*Attempt `json:",omitempty"`
}

type Contact struct {
	ID  int64
	Key string
	Address
	Message  json.RawMessage
	Sent     string
	Answer   json.RawMessage `json:",omitempty"`
	Answered string          `json:",omitempty"`
}

func (s *Store) recipient(tx *sql.Tx, actor project.Session, to Address) (project.Session, error) {
	if to.Attempt != nil {
		if actor != s.project.Manager || to.Job != "" {
			return project.Session{}, ErrAuthority
		}
		t, err := target(tx, *to.Attempt)
		return t.Session, err
	}
	if actor != s.project.Manager {
		// The coordinator refers matters to the manager. The architect and
		// each delegate can consult one another, not the other delegate.
		var allowed bool
		err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM initial_launches l CROSS JOIN production_entry e
 WHERE l.home=?1 AND l.session=?2 AND (
 (l.job IN (e.coordinator,e.architecture) AND ?3='manager') OR
 EXISTS(SELECT 1 FROM interface_comparisons p WHERE p.parent=e.architecture AND (
 (l.job=p.parent AND ?3 IN (p.first_call,p.second_call)) OR
 (l.job IN (p.first_call,p.second_call) AND ?3 IN (p.parent,'manager'))))))`, actor.Home, actor.ID, to.Job).Scan(&allowed)
		if err != nil {
			return project.Session{}, err
		}
		if !allowed {
			return project.Session{}, ErrAuthority
		}
		if to.Job == "manager" {
			return s.project.Manager, nil
		}
	}
	var recipient project.Session
	err := tx.QueryRow(`SELECT home,session FROM initial_launches WHERE job=? AND session IS NOT NULL`, to.Job).Scan(&recipient.Home, &recipient.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return project.Session{}, ErrAttempt
	}
	return recipient, err
}

// The Sessions callback only constructs an envelope, with no external I/O.
func (s *Store) Send(actor project.Session, key string, to Address, address func(project.Session) (json.RawMessage, error)) (int64, error) {
	if !completeRefs(key) {
		return 0, ErrChanged
	}
	var id int64
	err := s.change(func(tx *sql.Tx) error {
		recipient, err := s.recipient(tx, actor, to)
		if err != nil {
			return err
		}
		message, err := address(recipient)
		if err != nil {
			return err
		}
		data, err := json.Marshal(to)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO contacts(sender_home,sender,recipient_home,recipient,key,address,message,sent)
 VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(sender_home,sender,key) DO NOTHING`, actor.Home, actor.ID, recipient.Home, recipient.ID, key, string(data), string(message), now())
		if err != nil {
			return err
		}
		err = tx.QueryRow(`SELECT id FROM contacts WHERE sender_home=? AND sender=? AND key=? AND recipient_home=? AND recipient=? AND address=? AND message=?`, actor.Home, actor.ID, key, recipient.Home, recipient.ID, string(data), string(message)).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrChanged
		}
		return err
	})
	return id, err
}

func (s *Store) AnswerContact(actor project.Session, id int64, address func(project.Session) (json.RawMessage, error)) error {
	return s.change(func(tx *sql.Tx) error {
		var sender project.Session
		var prior sql.NullString
		err := tx.QueryRow(`SELECT sender_home,sender,answer FROM contacts WHERE id=? AND recipient_home=? AND recipient=?`, id, actor.Home, actor.ID).Scan(&sender.Home, &sender.ID, &prior)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrAuthority
		}
		if err != nil {
			return err
		}
		answer, err := address(sender)
		if err != nil {
			return err
		}
		if prior.Valid {
			if prior.String != string(answer) {
				return ErrChanged
			}
			return nil
		}
		_, err = tx.Exec(`UPDATE contacts SET answer=?,answered=? WHERE id=?`, string(answer), now(), id)
		return err
	})
}

func (s *Store) Contacts(actor project.Session, sent bool) ([]Contact, error) {
	where := "recipient_home=? AND recipient=? AND answer IS NULL"
	if sent {
		where = "sender_home=? AND sender=?"
	}
	rows, err := s.db.Query(`SELECT id,key,address,message,sent,answer,coalesce(answered,'') FROM contacts WHERE `+where+` ORDER BY id`, actor.Home, actor.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Contact
	for rows.Next() {
		var c Contact
		var to, message, answer []byte
		if err = rows.Scan(&c.ID, &c.Key, &to, &message, &c.Sent, &answer, &c.Answered); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(to, &c.Address); err != nil {
			return nil, err
		}
		c.Message, c.Answer = message, answer
		result = append(result, c)
	}
	return result, rows.Err()
}
