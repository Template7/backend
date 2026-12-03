package auth

import (
	"context"
	"sync"
	"time"

	"github.com/Template7/common/logger"
	"github.com/casbin/casbin/v3/persist"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// policyChannel carries "policy changed" notices between instances.
const policyChannel = "casbin:policy-updated"

// redisWatcher tells the other instances to reload their in-memory RBAC policies
// after this one changes them (role added on user creation, roles deleted, policy
// sync at startup). Without it an instance only sees changes made by others after
// a restart: a new user could log in on one instance but not another.
type redisWatcher struct {
	core       *redis.Client
	instanceId string // our own notices are ignored
	log        *logger.Logger

	mu       sync.Mutex
	callback func(string)
	cancel   context.CancelFunc
}

var _ persist.Watcher = (*redisWatcher)(nil)

// NewRedisWatcher subscribes to policy notices; Close stops it.
func NewRedisWatcher(core *redis.Client, log *logger.Logger) persist.Watcher {
	ctx, cancel := context.WithCancel(context.Background())
	w := &redisWatcher{
		core:       core,
		instanceId: uuid.NewString(),
		log:        log.WithService("policyWatcher"),
		cancel:     cancel,
	}

	sub := core.Subscribe(ctx, policyChannel)
	// wait for the subscription so no notice published after startup is missed
	if _, err := sub.Receive(ctx); err != nil {
		w.log.WithError(err).Error("fail to subscribe to policy updates; other instances' role changes need a restart to show")
	}
	go w.listen(ctx, sub)
	return w
}

func (w *redisWatcher) listen(ctx context.Context, sub *redis.PubSub) {
	defer func() { _ = sub.Close() }()
	ch := sub.Channel() // reconnects automatically
	for {
		select {
		case <-ctx.Done():
			return
		case msg, ok := <-ch:
			if !ok {
				return
			}
			if msg.Payload == w.instanceId {
				continue
			}
			w.mu.Lock()
			cb := w.callback
			w.mu.Unlock()
			if cb != nil {
				w.log.Debug("policy changed on another instance, reloading")
				cb(msg.Payload)
			}
		}
	}
}

func (w *redisWatcher) SetUpdateCallback(cb func(string)) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.callback = cb
	return nil
}

// publishTimeout bounds Update: casbin calls it while holding the enforcer lock,
// so a hanging Redis must not stall every permission check.
const publishTimeout = 2 * time.Second

// Update is called by casbin after every policy change made by this instance.
// It never fails: casbin would report the (already saved) change as failed, and
// callers would undo it. A missed notice is covered by the reload-on-missing-role
// fallback and by the next change.
func (w *redisWatcher) Update() error {
	ctx, cancel := context.WithTimeout(context.Background(), publishTimeout)
	defer cancel()
	if err := w.core.Publish(ctx, policyChannel, w.instanceId).Err(); err != nil {
		w.log.WithError(err).Error("fail to notify other instances of a policy change")
	}
	return nil
}

func (w *redisWatcher) Close() {
	w.cancel()
}
