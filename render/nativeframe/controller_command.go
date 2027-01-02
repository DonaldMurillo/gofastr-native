package nativeframe

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// open opens an instance of route. A failure goes to failed as a message.
func (c *Controller) open(route string, values map[string]string, done func(*session), failed func(string)) {
	command := nativeui.Command{Kind: "open", Route: route, Values: maps.Clone(values)}
	if viewport := c.reportedViewport(c.renderer.Capabilities); viewport != nil && c.connection != "" {
		command.Viewport = viewport
		c.sentViewport = *viewport
	}
	c.command(command, func(reply nativeui.Reply, err error) {
		if message := replyFailure(reply, err, "Couldn't open this screen."); message != "" {
			failed(message)
			return
		}
		if reply.Instance == "" || reply.Screen == nil {
			failed("Couldn't open this screen.")
			return
		}
		c.serial++
		c.opened++
		fresh := &session{instance: reply.Instance, screen: *reply.Screen, media: c.renderer.mapMedia(*reply.Screen), editor: reply.Editor,
			values: initialValues(*reply.Screen, reply.Editor), serial: c.serial, paneSerial: c.serial, listKey: c.serial, gridKey: c.serial, row: -1, opened: c.opened}
		if live := reply.Screen.Live; live != nil {
			fresh.dataVersion = firstNonEmpty(reply.DataVersion, live.Version)
		}
		if reply.Screen.View != nil && reply.ViewRevision != 0 {
			fresh.viewRevision, fresh.viewBase = reply.ViewRevision, reply.Screen.View
		}
		fresh.picked = initialSelection(*reply.Screen)
		fresh.tableOrder = initialTableOrder(*reply.Screen)
		done(fresh)
	})
}

// send sends a command for session s with its current buffer. change
// adds the command's own fields.
func (c *Controller) send(s *session, kind string, change func(*nativeui.Command), done func(nativeui.Reply, error)) {
	command := nativeui.Command{Kind: kind, Instance: s.instance, Revision: s.revision, Values: maps.Clone(s.values)}
	if change != nil {
		change(&command)
	}
	c.command(command, done)
}

// command sends one runtime command off the window's thread and hands its
// reply to done on it. Commands run one at a time, in the order sent.
func (c *Controller) command(command nativeui.Command, done func(nativeui.Reply, error)) {
	command.Version = nativeui.ProtocolVersion
	command.Connection = c.connection
	ticket := c.tickets
	c.tickets++
	c.run(func() func() {
		c.order.Lock()
		for c.serving != ticket {
			c.turn.Wait()
		}
		c.order.Unlock()
		defer func() {
			c.order.Lock()
			c.serving++
			c.turn.Broadcast()
			c.order.Unlock()
		}()
		reply, err := call(c.app, command)
		if command.Kind == "hello" && err == nil && reply.Error == nil {
			c.connected = reply.Connection
		}
		return func() { done(reply, err) }
	})
}

// Do not replay a command after a panic. It may already have committed.
func invokeCommand(app App, payload string) (encoded string, err error) {
	defer func() {
		if recover() != nil {
			err = fmt.Errorf("the app stopped processing the command before confirming its outcome")
		}
	}()
	return app.Command(payload)
}

func invokeHandle(app App, command nativeui.Command) (reply nativeui.Reply, err error) {
	defer func() {
		if recover() != nil {
			reply = nativeui.Reply{}
			err = fmt.Errorf("the app stopped processing the command before confirming its outcome")
		}
	}()
	return app.Handle(context.Background(), command), nil
}

func call(app App, command nativeui.Command) (nativeui.Reply, error) {
	var reply nativeui.Reply
	if app.Handle != nil {
		var err error
		reply, err = invokeHandle(app, command)
		if err != nil {
			return nativeui.Reply{}, err
		}
	} else {
		payload, err := json.Marshal(command)
		if err != nil {
			return nativeui.Reply{}, err
		}
		encoded, err := invokeCommand(app, string(payload))
		if err != nil {
			return nativeui.Reply{}, err
		}
		if err := json.Unmarshal([]byte(encoded), &reply); err != nil {
			return nativeui.Reply{}, fmt.Errorf("the app's reply is not valid: %w", err)
		}
	}
	if reply.Version != nativeui.ProtocolVersion {
		return nativeui.Reply{}, fmt.Errorf("the app replied with protocol version %d; this window reads version %d", reply.Version, nativeui.ProtocolVersion)
	}
	return reply, nil
}

// replyFailure is the message for a failed call or an error reply, or "".
func replyFailure(reply nativeui.Reply, err error, fallback string) string {
	switch {
	case err != nil:
		return err.Error()
	case reply.Error != nil:
		return firstNonEmpty(reply.Error.Message, fallback)
	}
	return ""
}

// begin marks a request in flight.
func (c *Controller) begin(status string) {
	c.busy, c.status = true, status
	c.changed()
}

// finish ends the request in flight, shows status, and runs the row or
// tab chosen meanwhile.
func (c *Controller) finish(status string) {
	c.busy, c.status = false, status
	c.changed()
	if close := c.closeAfterService; close != nil && !c.servicePending {
		c.closeAfterService = nil
		c.waiting = nil
		close()
		return
	}
	if close := c.fileClose; close != nil && !c.filePending {
		c.fileClose, c.waiting = nil, nil
		close()
		return
	}
	if next := c.waiting; next != nil {
		c.waiting = nil
		next()
	}
	c.flushQueries()
}

// flushQueries opens the queries set while busy or asking.
func (c *Controller) flushQueries() {
	for _, s := range c.stack {
		if c.busy || c.asking {
			break
		}
		if s.pending != nil {
			c.requery(s)
		}
	}
}

func requestID() string {
	var raw [12]byte
	_, _ = rand.Read(raw[:])
	return hex.EncodeToString(raw[:])
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
