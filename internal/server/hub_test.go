package server

import "testing"

func TestHubCount(t *testing.T) {
	h := newHub()
	if got := h.count(); got != 0 {
		t.Fatalf("count() inicial = %d, quer 0", got)
	}

	ch1, unsub1 := h.subscribe()
	ch2, unsub2 := h.subscribe()
	if got := h.count(); got != 2 {
		t.Fatalf("count() com 2 inscritos = %d, quer 2", got)
	}

	unsub1()
	if got := h.count(); got != 1 {
		t.Fatalf("count() após unsubscribe = %d, quer 1", got)
	}

	h.notify()
	select {
	case <-ch2:
	default:
		t.Fatal("notify não avisou o inscrito restante")
	}
	select {
	case <-ch1:
		t.Fatal("notify avisou um inscrito já removido")
	default:
	}

	unsub2()
	if got := h.count(); got != 0 {
		t.Fatalf("count() final = %d, quer 0", got)
	}
}

// Sem subscribers SSE o polling não pode recalcular o estado: é isso que evita
// execs de pactl/D-Bus 24/7 sem ninguém consumindo o resultado.
func TestEvaluateIfSubscribedSemSubscribers(t *testing.T) {
	srv := testServer()

	srv.evaluateIfSubscribed()
	srv.stateMu.Lock()
	empty := srv.lastState == nil
	srv.stateMu.Unlock()
	if !empty {
		t.Fatalf("estado recalculado sem subscribers: %s", srv.lastState)
	}

	changes, unsubscribe := srv.hub.subscribe()
	defer unsubscribe()

	srv.evaluateIfSubscribed()
	srv.stateMu.Lock()
	empty = srv.lastState == nil
	srv.stateMu.Unlock()
	if empty {
		t.Fatal("estado não recalculado com 1 subscriber")
	}
	select {
	case <-changes:
	default:
		t.Fatal("subscriber não foi avisado da mudança de estado")
	}
}
