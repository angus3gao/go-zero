package internal

import (
	"strings"

	"github.com/zeromicro/go-zero/core/discov"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/zrpc/resolver/internal/targets"
	"google.golang.org/grpc/resolver"
)

type discovBuilder struct{}

func (b *discovBuilder) Build(target resolver.Target, cc resolver.ClientConn, _ resolver.BuildOptions) (
	resolver.Resolver, error) {
	hosts := strings.FieldsFunc(targets.GetHosts(target), func(r rune) bool {
		return r == EndpointSepChar
	})
	sub, err := discov.NewSubscriber(hosts, targets.GetKey(target))
	if err != nil {
		return nil, err
	}

	update := func() {
		addrs := resolveAddresses(sub.Values())
		if err := cc.UpdateState(resolver.State{
			Addresses: addrs,
		}); err != nil {
			logx.Error(err)
		}
	}
	sub.AddListener(update)
	update()

	return &discovResolver{
		cc:  cc,
		sub: sub,
	}, nil
}

func resolveAddresses(values []string) []resolver.Address {
	addrs := make([]resolver.Address, 0, min(len(values), subsetSize))
	for _, val := range subset(values, len(values)) {
		info, err := discov.DecodePublishInfo(val)
		if err != nil {
			logx.Errorf("invalid service record: %v", err)
			continue
		}
		addrs = append(addrs, resolver.Address{Addr: info.Addr, ServerName: info.ServerName})
		if len(addrs) == subsetSize {
			break
		}
	}
	return addrs
}

func (b *discovBuilder) Scheme() string {
	return DiscovScheme
}

type discovResolver struct {
	cc  resolver.ClientConn
	sub *discov.Subscriber
}

func (r *discovResolver) Close() {
	r.sub.Close()
}

func (r *discovResolver) ResolveNow(_ resolver.ResolveNowOptions) {
}
