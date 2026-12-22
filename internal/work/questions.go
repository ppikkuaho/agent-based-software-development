package work

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"gui2/internal/project"
)

// Sessions supplies the addressed message. Work ties its lifetime to the
// exact attempt: a message is not a wait, and an answer is not a new job.
type QuestionRef struct {
	Attempt
	Key string
}

type Question struct {
	issued string
	QuestionRef
	Message json.RawMessage
	Answer  string           `json:",omitempty"`
	Relay   *project.Session `json:",omitempty"`
	Waiting bool
}

var ErrWaiting = errors.New("assignment is waiting for an answer")

const questionsSchema = `
CREATE TABLE IF NOT EXISTS questions (
 ticket TEXT NOT NULL, attempt INTEGER NOT NULL, key TEXT NOT NULL, message TEXT NOT NULL,
 asked TEXT NOT NULL, waited TEXT, answer TEXT, relay_home TEXT, relay_id TEXT,
 answered TEXT, issued TEXT, delivered TEXT, PRIMARY KEY(ticket,attempt,key),
 FOREIGN KEY(ticket,attempt) REFERENCES targets(ticket,attempt)
);
CREATE UNIQUE INDEX IF NOT EXISTS one_wait ON questions(ticket,attempt)
 WHERE waited IS NOT NULL AND issued IS NULL;`

func currentWorker(tx *sql.Tx, t Target) error {
	actual, err := target(tx, t.Attempt)
	if err != nil {
		return err
	}
	if actual != t {
		return ErrAttempt
	}
	r, err := receipt(tx, t.Attempt)
	if err != nil {
		return err
	}
	if r != nil {
		return ErrAttempt
	}
	return nil
}

func (s *Store) Ask(t Target, key string, msg json.RawMessage) error {
	if strings.TrimSpace(key) == "" || !json.Valid(msg) {
		return errors.New("question key and message required")
	}
	return s.change(func(tx *sql.Tx) error {
		if err := currentWorker(tx, t); err != nil {
			return err
		}
		res, err := tx.Exec(`INSERT INTO questions(ticket,attempt,key,message,asked) VALUES(?,?,?,?,?)
		 ON CONFLICT(ticket,attempt,key) DO NOTHING`, t.Ticket, t.Number, key, string(msg), now())
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil || n == 1 {
			return err
		}
		var existing string
		if err = tx.QueryRow(`SELECT message FROM questions WHERE ticket=? AND attempt=? AND key=?`, t.Ticket, t.Number, key).Scan(&existing); err != nil {
			return err
		}
		if existing != string(msg) {
			return ErrChanged
		}
		return nil
	})
}

func (s *Store) Wait(t Target, key string) error {
	return s.change(func(tx *sql.Tx) error {
		if err := currentWorker(tx, t); err != nil {
			return err
		}
		res, err := tx.Exec(`UPDATE questions SET waited=COALESCE(waited,?) WHERE ticket=? AND attempt=? AND key=? AND issued IS NULL`, now(), t.Ticket, t.Number, key)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err == nil && n == 0 {
			return ErrAttempt
		}
		return err
	})
}

// Only the bound manager can relay during the assisted handover. The sender
// and the subject come from stored facts, not fields in the answer text.
func (s *Store) Answer(manager project.Session, ref QuestionRef, text string) error {
	if s.project.Manager != manager {
		return ErrAuthority
	}
	if strings.TrimSpace(text) == "" {
		return errors.New("empty answer")
	}
	return s.change(func(tx *sql.Tx) error {
		var old sql.NullString
		err := tx.QueryRow(`SELECT answer FROM questions WHERE ticket=? AND attempt=? AND key=?`, ref.Ticket, ref.Number, ref.Key).Scan(&old)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrAttempt
		}
		if err != nil {
			return err
		}
		if old.Valid {
			if old.String != text {
				return ErrChanged
			}
			return nil
		}
		r, err := receipt(tx, ref.Attempt)
		if err != nil {
			return err
		}
		if r != nil {
			return ErrAttempt
		}
		_, err = tx.Exec(`UPDATE questions SET answer=?,answered=?,relay_home=?,relay_id=? WHERE ticket=? AND attempt=? AND key=?`, text, now(), manager.Home, manager.ID, ref.Ticket, ref.Number, ref.Key)
		return err
	})
}

func (s *Store) Inbox(manager project.Session) ([]Question, error) {
	if manager != s.project.Manager {
		return nil, ErrAuthority
	}
	rows, err := s.db.Query(`SELECT ticket,attempt,key,message,waited IS NOT NULL FROM questions JOIN attempts USING(ticket,attempt) WHERE answer IS NULL AND submission IS NULL ORDER BY asked`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Question{}
	for rows.Next() {
		var q Question
		var msg string
		if err = rows.Scan(&q.Ticket, &q.Number, &q.Key, &msg, &q.Waiting); err != nil {
			return nil, err
		}
		q.Message = json.RawMessage(msg)
		out = append(out, q)
	}
	return out, rows.Err()
}

func waiting(q queryer, a Attempt) (*Question, error) {
	question := Question{QuestionRef: QuestionRef{Attempt: a}, Waiting: true}
	var msg string
	var answer, home, sid sql.NullString
	err := q.QueryRow(`SELECT key,message,answer,relay_home,relay_id FROM questions WHERE ticket=? AND attempt=? AND waited IS NOT NULL AND issued IS NULL`, a.Ticket, a.Number).Scan(&question.Key, &msg, &answer, &home, &sid)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	question.Message = json.RawMessage(msg)
	if answer.Valid {
		question.Answer = answer.String
		question.Relay = &project.Session{Home: home.String, ID: sid.String}
	}
	return &question, nil
}

// Replies reads answers for a working implementer. This is not a wake,
// an issue reservation or confirmation that the caller saw the response.
func (s *Store) Replies(t Target) ([]Question, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = currentWorker(tx, t); err != nil {
		return nil, err
	}
	rows, err := tx.Query(`SELECT key,answer,relay_home,relay_id FROM questions
 WHERE ticket=? AND attempt=? AND answer IS NOT NULL AND waited IS NULL ORDER BY answered,key`, t.Ticket, t.Number)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var replies []Question
	for rows.Next() {
		q := Question{QuestionRef: QuestionRef{Attempt: t.Attempt}, Relay: &project.Session{}}
		if err = rows.Scan(&q.Key, &q.Answer, &q.Relay.Home, &q.Relay.ID); err != nil {
			return nil, err
		}
		replies = append(replies, q)
	}
	return replies, rows.Err()
}

func (s *Store) Waiting(a Attempt) (*Question, error) { return waiting(s.db, a) }

// Reserve before transport. A crash or uncertain send after this point
// requires inspecting the original session, not automatic redelivery.
func (s *Store) TakeReply(t Target) (*Question, error) {
	var chosen *Question
	err := s.change(func(tx *sql.Tx) error {
		if err := currentWorker(tx, t); err != nil {
			return err
		}
		q, err := waiting(tx, t.Attempt)
		if err != nil {
			return err
		}
		if q == nil {
			return ErrAttempt
		}
		if q.Relay == nil {
			return ErrWaiting
		}
		if _, err = activeTicket(tx, t.Ticket); err != nil {
			return err
		}
		q.issued = now()
		_, err = tx.Exec(`UPDATE questions SET issued=? WHERE ticket=? AND attempt=? AND key=?`, q.issued, t.Ticket, t.Number, q.Key)
		chosen = q
		return err
	})
	if err != nil {
		return nil, err
	}
	return chosen, nil
}

// A synchronous exec failure did not send the answer. Reopen only this
// reservation, never a delivered reply or a later issue of the same key.
func (s *Store) ReplyNotStarted(q *Question) error {
	if q == nil || q.issued == "" {
		return ErrAttempt
	}
	res, err := s.db.Exec(`UPDATE questions SET issued=NULL WHERE ticket=? AND attempt=? AND key=? AND issued=? AND delivered IS NULL`, q.Ticket, q.Number, q.Key, q.issued)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return ErrAttempt
	}
	return err
}

func (s *Store) Delivered(ref QuestionRef, recipient project.Session) error {
	if _, err := s.Target(ref.Attempt, recipient); err != nil {
		return err
	}
	res, err := s.db.Exec(`UPDATE questions SET delivered=COALESCE(delivered,?) WHERE ticket=? AND attempt=? AND key=? AND issued IS NOT NULL`, now(), ref.Ticket, ref.Number, ref.Key)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return ErrAttempt
	}
	return err
}

// RecoverWait can only return an existing answered, unissued wait. It
// grants no new capacity and does not infer a reply from an old receipt.
func (s *Store) RecoverWait(manager project.Session, ref QuestionRef) (Assignment, Target, error) {
	if manager != s.project.Manager {
		return Assignment{}, Target{}, ErrAuthority
	}
	var a Assignment
	var t Target
	err := s.change(func(tx *sql.Tx) error {
		if _, err := activeTicket(tx, ref.Ticket); err != nil {
			return err
		}
		q, err := waiting(tx, ref.Attempt)
		if err != nil {
			return err
		}
		if q == nil || q.QuestionRef != ref {
			return ErrAttempt
		}
		if q.Relay == nil {
			return ErrWaiting
		}
		t, err = target(tx, ref.Attempt)
		if err != nil {
			return err
		}
		var details string
		if err = tx.QueryRow(`SELECT started,details FROM attempts JOIN tickets USING(ticket) WHERE ticket=? AND attempt=? AND submission IS NULL`, ref.Ticket, ref.Number).Scan(&a.Started, &details); err != nil {
			return err
		}
		a.Attempt = ref.Attempt
		return json.Unmarshal([]byte(details), &a.Order)
	})
	if err != nil {
		return Assignment{}, Target{}, err
	}
	return a, t, nil
}
