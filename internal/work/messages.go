package work

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"gui2/internal/project"
)

// A message is conversation. Sending one asks for no work, grants nothing and
// does not wait. A wait is the separate choice of a worker not to be reminded
// until it has news. It can check and submit all the same.
const messageSchema = `
CREATE TABLE IF NOT EXISTS messages (
 id INTEGER PRIMARY KEY AUTOINCREMENT, sender_home TEXT NOT NULL, sender TEXT NOT NULL, sender_role TEXT NOT NULL,
 recipient_home TEXT NOT NULL, recipient TEXT NOT NULL, body TEXT NOT NULL,
 reply_to INTEGER REFERENCES messages(id), sent TEXT NOT NULL, accepted TEXT, problem TEXT,
 about TEXT, UNIQUE(recipient_home,recipient,about)
);
CREATE INDEX IF NOT EXISTS pending_messages ON messages(recipient_home,recipient) WHERE accepted IS NULL;
CREATE TABLE IF NOT EXISTS waits (
 ticket TEXT NOT NULL, attempt INTEGER NOT NULL, message INTEGER NOT NULL REFERENCES messages(id),
 registered TEXT NOT NULL, PRIMARY KEY(ticket,attempt,message),
 FOREIGN KEY(ticket,attempt) REFERENCES targets(ticket,attempt)
);`

// people names every conversation of the project. ?1 and ?2 are the manager.
// Any of them may write to any other. Whom to ask is guidance, not a rule here.
const people = `WITH people(role,job,home,session,ticket) AS (
 SELECT 'manager','manager',?1,?2,NULL
 UNION ALL SELECT CASE job WHEN coordinator THEN 'coordinator' WHEN architecture THEN 'architect' ELSE job END,job,home,session,NULL
  FROM initial_launches LEFT JOIN production_entry WHERE session IS NOT NULL
 UNION ALL SELECT ticket||'/'||attempt,NULL,home,session,ticket FROM targets) `

// meant is whom the implementer of people.ticket means by the planner: without a
// design whoever recorded its order, or that of the ticket that it corrects.
// Otherwise, and for anybody else, plannerOf knows.
var meant = `coalesce((SELECT nullif(d.author,'') FROM tickets t JOIN tickets o ON o.revision=t.revision
 JOIN normal_claims c ON c.ticket=o.ticket JOIN ticket_details d ON d.revision=c.detail
 WHERE t.ticket=people.ticket AND t.revision IN ` + undesigned + `),` + plannerOf("people.ticket") + `)`

type Peer struct {
	Role, Session string
	home          string
}

func (s *Store) peers(q interface {
	Query(string, ...any) (*sql.Rows, error)
}, actor project.Session, name string, all bool) ([]Peer, error) {
	m := s.project.Manager
	rows, err := q.Query(people+`SELECT role,home,session FROM people
 WHERE NOT (home=?3 AND session=?4) AND (?5='' OR role=?5 OR session=?5)
 AND (?6 OR ticket IS NULL OR ticket NOT IN (SELECT ticket FROM tickets WHERE completed IS NOT NULL UNION SELECT ticket FROM withdrawn))`,
		m.Home, m.ID, actor.Home, actor.ID, name, all)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Peer
	for rows.Next() {
		var p Peer
		if err = rows.Scan(&p.Role, &p.home, &p.Session); err != nil {
			return nil, err
		}
		result = append(result, p)
	}
	return result, rows.Err()
}

// Peers lists the other conversations of the project. Implementers whose ticket
// is merged or withdrawn are there only with all, as are designers and
// reviewers who owe nothing.
func (s *Store) Peers(actor project.Session, all bool) ([]Peer, error) {
	peers, err := s.peers(s.db, actor, "", all)
	if err != nil || all {
		return peers, err
	}
	owed, err := s.Owed()
	return slices.DeleteFunc(peers, func(p Peer) bool {
		return (strings.HasPrefix(p.Role, designJob("")) || strings.HasPrefix(p.Role, FunctionalQA+":") || strings.HasPrefix(p.Role, CodeReview+":")) && !slices.ContainsFunc(owed, func(o Owed) bool { return o.Job == p.Role })
	}), err
}

type Message struct {
	ID                int64
	From, To, Text    string
	ReplyTo           int64 `json:",omitempty"`
	Sent              string
	Accepted, Problem string `json:",omitempty"`
	sender, recipient project.Session
}

func (m Message) Recipient() project.Session { return m.recipient }

const messages = `SELECT id,sender_role,sender_home,sender,recipient_home,recipient,body,coalesce(reply_to,0),sent,coalesce(accepted,''),
 CASE WHEN accepted IS NOT NULL THEN '' WHEN (SELECT paused FROM project_control) THEN 'project paused' ELSE coalesce(problem,'') END FROM messages `

func (s *Store) messages(where string, args ...any) ([]Message, error) {
	rows, err := s.db.Query(messages+where+` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Message
	for rows.Next() {
		var m Message
		if err = rows.Scan(&m.ID, &m.From, &m.sender.Home, &m.sender.ID, &m.recipient.Home, &m.recipient.ID, &m.Text, &m.ReplyTo, &m.Sent, &m.Accepted, &m.Problem); err != nil {
			return nil, err
		}
		if m.To = m.recipient.ID; m.sender.ID != "" {
			m.From += " " + m.sender.ID
		}
		result = append(result, m)
	}
	return result, rows.Err()
}

// Send addresses a role or session of the project, or replies to whoever sent
// this conversation the given message. Equal words are separate messages.
func (s *Store) Send(actor project.Session, to string, reply int64, text string) (Message, error) {
	if !completeRefs(text) || !utf8.ValidString(text) || (to == "") == (reply == 0) {
		return Message{}, errors.New("message text and one recipient or message to reply to required")
	}
	var id int64
	err := s.change(func(tx *sql.Tx) error {
		var from, planner string
		err := tx.QueryRow(people+`SELECT role,`+meant+` FROM people WHERE home=?3 AND session=?4`, s.project.Manager.Home, s.project.Manager.ID, actor.Home, actor.ID).Scan(&from, &planner)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrAuthority
		}
		if err != nil {
			return err
		}
		var dest project.Session
		if reply != 0 {
			err = tx.QueryRow(`SELECT sender_home,sender FROM messages WHERE id=? AND recipient_home=? AND recipient=?`, reply, actor.Home, actor.ID).Scan(&dest.Home, &dest.ID)
			if errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("%w: message %d was not sent here", ErrAuthority, reply)
			}
			if err == nil && dest.ID == "" {
				return fmt.Errorf("message %d is from GUI 2 and nobody reads an answer; write to an agent with gui2 message send", reply)
			}
		} else {
			if to == Planner {
				to = planner
			}
			var found []Peer
			found, err = s.peers(tx, actor, to, true)
			for _, p := range found {
				next := project.Session{Home: p.home, ID: p.Session}
				if dest.ID != "" && dest != next {
					return fmt.Errorf("%q is more than one session; see gui2 message peers", to)
				}
				dest = next
			}
			if err == nil && dest.ID == "" {
				return fmt.Errorf("nobody called %q on this project; see gui2 message peers", to)
			}
		}
		if err != nil {
			return err
		}
		return tx.QueryRow(`INSERT INTO messages(sender_home,sender,sender_role,recipient_home,recipient,body,reply_to,sent) VALUES(?,?,?,?,?,?,nullif(?,0),?) RETURNING id`,
			actor.Home, actor.ID, from, dest.Home, dest.ID, text, reply, now()).Scan(&id)
	})
	if err != nil {
		return Message{}, err
	}
	sent, err := s.messages(`WHERE id=?`, id)
	if err != nil {
		return Message{}, err
	}
	return sent[0], nil
}

// Tell puts a notice from GUI 2 itself into a conversation, once for each fact
// it is about. Whoever repeats a look finds the notice already there.
func (s *Store) Tell(to project.Session, about, text string) (told bool, err error) {
	err = s.change(func(tx *sql.Tx) error {
		// A conflicting insert would still use up a number, and so look like a
		// change to whoever waits for one.
		var paused, before bool
		if err := tx.QueryRow(`SELECT paused,EXISTS(SELECT 1 FROM messages WHERE recipient_home=? AND recipient=? AND about=?) FROM project_control`, to.Home, to.ID, about).Scan(&paused, &before); err != nil || before {
			return err
		}
		if paused {
			return ErrPaused
		}
		told = true
		_, err := tx.Exec(`INSERT INTO messages(sender_home,sender,sender_role,recipient_home,recipient,body,sent,about) VALUES('','','GUI 2',?,?,?,?,?)`, to.Home, to.ID, text, now(), about)
		return err
	})
	return told && err == nil, err
}

// Told says whether this conversation was told of the fact.
func (s *Store) Told(to project.Session, about string) (told bool, err error) {
	err = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM messages WHERE recipient_home=? AND recipient=? AND about=?)`, to.Home, to.ID, about).Scan(&told)
	return told, err
}

// Heard is the last message from an agent or the user's manager that this
// conversation took. Notices do not count, so they never set off another.
func (s *Store) Heard(session project.Session) (id int64, err error) {
	err = s.db.QueryRow(`SELECT coalesce(max(id),0) FROM messages WHERE recipient_home=? AND recipient=? AND accepted IS NOT NULL AND sender<>''`, session.Home, session.ID).Scan(&id)
	return id, err
}

func (s *Store) Sent(actor project.Session) ([]Message, error) {
	return s.messages(`WHERE sender_home=? AND sender=?`, actor.Home, actor.ID)
}

// Read is one message again, for its sender and its recipient only.
func (s *Store) Read(actor project.Session, id int64) (Message, error) {
	found, err := s.messages(`WHERE id=?1 AND (sender_home=?2 AND sender=?3 OR recipient_home=?2 AND recipient=?3)`, id, actor.Home, actor.ID)
	if err == nil && len(found) == 0 {
		err = fmt.Errorf("%w: message %d was neither sent by you nor to you", ErrAuthority, id)
	}
	if err != nil {
		return Message{}, err
	}
	return found[0], nil
}

// Pending is input the recipient has not saved yet. A running turn takes it,
// also during a pause. Whoever would begin a turn for it asks Wakes.
func (s *Store) Pending(to project.Session) ([]Message, error) {
	return s.messages(`WHERE recipient_home=? AND recipient=? AND accepted IS NULL`, to.Home, to.ID)
}

// OffTheList begins the recorded reason why an implementer gets no turn whose
// model left the project's list.
const OffTheList = "The project's list no longer allows "

// UnknownField begins it if the entry of the model has a field that this build
// does not know.
const UnknownField = "This build does not know "

// Once its ticket is merged or was taken from it, a message refused for that reason
// has nobody left to decide about it. It begins no turn any more, and
// stays recorded as not taken. If the implementer gets a turn after all, it takes it.
var wakes = `accepted IS NULL AND NOT (SELECT paused FROM project_control)
 AND NOT ((coalesce(problem,'') LIKE '` + strings.ReplaceAll(OffTheList, "'", "''") + `%' OR coalesce(problem,'') LIKE '` + UnknownField + `%') AND NOT EXISTS(SELECT 1 FROM targets a JOIN tickets USING(ticket)
  WHERE home=recipient_home AND session=recipient AND completed IS NULL AND ticket NOT IN (SELECT ticket FROM withdrawn) AND ` + notTaken + `))`

// Wakes is the pending input that may begin a turn: none during a pause, and
// none that ended with the ticket.
func (s *Store) Wakes(to project.Session) ([]Message, error) {
	return s.messages(`WHERE recipient_home=? AND recipient=? AND `+wakes, to.Home, to.ID)
}

// PendingRecipients returns the first message that may begin a turn, for each conversation.
func (s *Store) PendingRecipients() ([]Message, error) {
	return s.messages(`WHERE id IN (SELECT min(id) FROM messages WHERE ` + wakes + ` GROUP BY recipient_home,recipient)`)
}

// Accept follows the recipient's own save of the text. It says the message is
// part of that conversation, not that it was understood or answered.
func (s *Store) Accept(to project.Session, ids []int64) error { return s.received(to, ids, now()) }

// GiveBack makes messages pending again whose turn ended because the model
// service could answer nobody. The recipient knows their text and is not told
// twice, but somebody has to give it another turn.
func (s *Store) GiveBack(to project.Session, ids []int64) error { return s.received(to, ids, nil) }

func (s *Store) received(to project.Session, ids []int64, at any) error {
	return s.change(func(tx *sql.Tx) error {
		for _, id := range ids {
			if _, err := tx.Exec(`UPDATE messages SET accepted=?1 WHERE id=?2 AND recipient_home=?3 AND recipient=?4 AND (accepted IS NULL)<>(?1 IS NULL)`, at, id, to.Home, to.ID); err != nil {
				return err
			}
		}
		return nil
	})
}

// Undelivered shows senders why a conversation has not taken its input yet.
func (s *Store) Undelivered(to project.Session, reason string) error {
	_, err := s.db.Exec(`UPDATE messages SET problem=?1 WHERE recipient_home=?2 AND recipient=?3 AND accepted IS NULL AND problem IS NOT ?1`, reason, to.Home, to.ID)
	return nameFullDisk(s.project, err)
}

// Wait keeps the reminder away until the worker has taken a message from an
// agent after the one it sent last. If it sent none, or has taken one since,
// there is nothing to wait for, and nothing is recorded.
func (s *Store) Wait(t Target) (open bool, err error) {
	err = s.change(func(tx *sql.Tx) error {
		if actual, err := target(tx, t.Attempt); err != nil {
			return err
		} else if actual != t {
			return ErrAttempt
		}
		if r, err := receipt(tx, t.Attempt); err != nil {
			return err
		} else if r != nil {
			return ErrAttempt
		}
		if _, err := tx.Exec(`INSERT INTO waits(ticket,attempt,message,registered) SELECT ?,?,message,?
 FROM (SELECT max(id) AS message FROM messages WHERE sender_home=? AND sender=?) w WHERE message IS NOT NULL AND `+news+` IS NULL
 ON CONFLICT DO NOTHING`, t.Ticket, t.Number, now(), t.Session.Home, t.Session.ID); err != nil {
			return err
		}
		id, err := waiting(tx, t.Attempt)
		open = id != 0
		return err
	})
	return open, err
}

// news is when the asker of the wait w first took a message from an agent after
// its question. It need not be a reply, and can have been sent before.
const news = `(SELECT r.accepted FROM messages m JOIN messages r ON r.recipient_home=m.sender_home AND r.recipient=m.sender
 WHERE m.id=w.message AND r.sender<>'' AND julianday(r.accepted)>=julianday(m.sent) ORDER BY julianday(r.accepted) LIMIT 1)`

// waiting returns the oldest question for which this attempt still waits. It
// does not wait any more if an agent's message is there and could not be
// delivered: then somebody has to hear that it is out of reach.
func waiting(q queryer, a Attempt) (int64, error) {
	var id int64
	err := q.QueryRow(`SELECT coalesce(min(message),0) FROM waits w WHERE ticket=? AND attempt=?
 AND `+news+` IS NULL AND NOT EXISTS(SELECT 1 FROM messages m JOIN messages r ON r.recipient_home=m.sender_home AND r.recipient=m.sender
 WHERE m.id=w.message AND r.sender<>'' AND r.accepted IS NULL AND r.problem IS NOT NULL)`, a.Ticket, a.Number).Scan(&id)
	return id, err
}
