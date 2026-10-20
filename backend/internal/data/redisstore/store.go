// Package redisstore owns the shared, disposable memory transport. PostgreSQL remains
// authoritative for business data and task state; login sessions live only here.
package redisstore

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
)

type Store struct{ client *redis.Client }

func New(address, password string) *Store {
	return &Store{client: redis.NewClient(&redis.Options{
		Addr: address, Password: password, PoolSize: 8, MaxRetries: 1,
		DialTimeout: 2 * time.Second, ReadTimeout: 2 * time.Second, WriteTimeout: 2 * time.Second,
		PoolTimeout: 2 * time.Second, ContextTimeoutEnabled: true,
	})}
}

func (s *Store) Ping(ctx context.Context) error { return s.client.Ping(ctx).Err() }
func (s *Store) Close() error                   { return s.client.Close() }

func (s *Store) Get(ctx context.Context, key string) ([]byte, bool, error) {
	value, err := s.client.Get(ctx, key).Bytes()
	if err == redis.Nil {
		return nil, false, nil
	}
	return value, err == nil, err
}
func (s *Store) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	return s.client.Set(ctx, key, value, ttl).Err()
}
func (s *Store) Delete(ctx context.Context, key string) error { return s.client.Del(ctx, key).Err() }

// Index disposable keys by owner so revocation needs no database row or global key scan.
// Expired members are pruned on issuance, and the index expires with its latest member.
var setIndexed = redis.NewScript(`
for _, key in ipairs(redis.call('SMEMBERS', KEYS[1])) do
 if redis.call('EXISTS', key) == 0 then redis.call('SREM', KEYS[1], key) end
end
redis.call('SADD', KEYS[1], KEYS[2])
redis.call('SET', KEYS[2], ARGV[1], 'PX', ARGV[2])
local expires = redis.call('PEXPIRETIME', KEYS[2])
if redis.call('PEXPIRETIME', KEYS[1]) < expires then
 redis.call('PEXPIREAT', KEYS[1], expires)
end
return 1`)

func (s *Store) SetIndexed(ctx context.Context, index, key string, value []byte, ttl time.Duration) error {
	return setIndexed.Run(ctx, s.client, []string{index, key}, value, ttl.Milliseconds()).Err()
}

var deleteIndexed = redis.NewScript(`
redis.call('DEL', KEYS[2])
return redis.call('SREM', KEYS[1], KEYS[2])`)

func (s *Store) DeleteIndexed(ctx context.Context, index, key string) error {
	return deleteIndexed.Run(ctx, s.client, []string{index, key}).Err()
}

var deleteIndex = redis.NewScript(`
for _, key in ipairs(redis.call('SMEMBERS', KEYS[1])) do redis.call('DEL', key) end
return redis.call('DEL', KEYS[1])`)

func (s *Store) DeleteIndex(ctx context.Context, index string) error {
	return deleteIndex.Run(ctx, s.client, []string{index}).Err()
}
func (s *Store) Reserve(ctx context.Context, key string, ttl time.Duration) error {
	return s.client.SetNX(ctx, key, "", ttl).Err()
}

// Delete only a reservation, never a result another delivery already published.
var discard = redis.NewScript(`if redis.call('GET', KEYS[1]) == '' then return redis.call('DEL', KEYS[1]) end return 0`)

func (s *Store) DiscardReservation(ctx context.Context, key string) error {
	return discard.Run(ctx, s.client, []string{key}).Err()
}
func (s *Store) Exists(ctx context.Context, keys []string) ([]bool, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	pipe := s.client.Pipeline()
	commands := make([]*redis.IntCmd, len(keys))
	for i, key := range keys {
		commands[i] = pipe.Exists(ctx, key)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return nil, err
	}
	values := make([]bool, len(keys))
	for i, cmd := range commands {
		values[i] = cmd.Val() > 0
	}
	return values, nil
}
func (s *Store) Publish(ctx context.Context, channel string, value []byte) error {
	return s.client.Publish(ctx, channel, value).Err()
}

// One subscription per result kind and server, rather than one Redis connection per browser.
// Pub/Sub is a wake-up signal; the expiring key supports recovery after a missed signal.
func (s *Store) Listen(ctx context.Context, channel string, receive func([]byte)) error {
	sub := s.client.Subscribe(ctx, channel)
	defer sub.Close()
	if _, err := sub.Receive(ctx); err != nil {
		return err
	}
	ch := sub.Channel()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case msg, ok := <-ch:
			if !ok {
				return nil
			}
			receive([]byte(msg.Payload))
		}
	}
}
