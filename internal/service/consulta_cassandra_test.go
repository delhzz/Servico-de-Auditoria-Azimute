package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"api-auditoria/internal/dominio"
)

// leituraCassandraFake guarda registros por dia (ações do usuário, já da mais
// nova para a mais antiga) e a linha do tempo de uma entidade.
type leituraCassandraFake struct {
	porDia     map[time.Time][]dominio.Registro
	historico  []dominio.Registro
	diasLidos  []time.Time
	ultimoDe   time.Time
	ultimoAte  time.Time
	lidosTotal int
}

func (f *leituraCassandraFake) PercorrerHistorico(_ context.Context, _, _ string, de, ate time.Time,
	visitar func(dominio.Registro) bool) error {
	f.ultimoDe, f.ultimoAte = de, ate
	for _, r := range f.historico {
		f.lidosTotal++
		if !visitar(r) {
			return nil
		}
	}
	return nil
}

func (f *leituraCassandraFake) PercorrerAcoesDoDia(_ context.Context, _ string, dia, de, ate time.Time,
	visitar func(dominio.Registro) bool) (bool, error) {
	f.diasLidos = append(f.diasLidos, dia)
	f.ultimoDe, f.ultimoAte = de, ate
	for _, r := range f.porDia[dia] {
		f.lidosTotal++
		if !visitar(r) {
			return false, nil
		}
	}
	return true, nil
}

func registro(id string, quando time.Time) dominio.Registro {
	return dominio.Registro{Mensagem: dominio.Mensagem{ID: id, OcorridoEm: quando}}
}

func dia(a int, m time.Month, d int) time.Time { return time.Date(a, m, d, 0, 0, 0, 0, time.UTC) }

func TestAcoesDoUsuario_PadraoUltimos30Dias(t *testing.T) {
	leitura := &leituraCassandraFake{}
	c := NovaConsultaCassandra(leitura)
	agora := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	c.agora = func() time.Time { return agora }

	if _, err := c.AcoesDoUsuario(context.Background(), "u-1", dominio.Filtro{}); err != nil {
		t.Fatal(err)
	}
	if !leitura.ultimoAte.Equal(agora) || !leitura.ultimoDe.Equal(agora.Add(-PeriodoPadraoAcoes)) {
		t.Fatalf("período = [%v, %v), queria os 30 dias antes de agora", leitura.ultimoDe, leitura.ultimoAte)
	}
	// 15/11 10:00 até 15/12 10:00 toca 31 dias (partições), do mais novo ao mais antigo.
	if n := len(leitura.diasLidos); n != 31 {
		t.Fatalf("dias lidos = %d, queria 31", n)
	}
	if !leitura.diasLidos[0].Equal(dia(2026, 12, 15)) || !leitura.diasLidos[30].Equal(dia(2026, 11, 15)) {
		t.Fatalf("ordem dos dias errada: primeiro %v, último %v", leitura.diasLidos[0], leitura.diasLidos[30])
	}
}

func TestAcoesDoUsuario_Limites(t *testing.T) {
	c := NovaConsultaCassandra(&leituraCassandraFake{})
	de := dia(2026, 9, 1)

	casos := []struct {
		nome     string
		usuario  string
		f        dominio.Filtro
		querErro bool
	}{
		{"exatamente 90 dias", "u-1", dominio.Filtro{De: de, Ate: de.Add(PeriodoMaximoAcoes)}, false},
		{"91 dias", "u-1", dominio.Filtro{De: de, Ate: de.Add(PeriodoMaximoAcoes + 24*time.Hour)}, true},
		{"de depois de ate", "u-1", dominio.Filtro{De: de, Ate: de.Add(-time.Hour)}, true},
		{"sem usuário", "", dominio.Filtro{}, true},
		{"página funda demais", "u-1", dominio.Filtro{Pagina: 1000, Limite: 200}, true},
	}
	for _, caso := range casos {
		t.Run(caso.nome, func(t *testing.T) {
			_, err := c.AcoesDoUsuario(context.Background(), caso.usuario, caso.f)
			if (err != nil) != caso.querErro {
				t.Fatalf("erro = %v, queria erro? %v", err, caso.querErro)
			}
			if err != nil && !errors.Is(err, dominio.ErrFiltroInvalido) {
				t.Fatalf("erro deveria ser ErrFiltroInvalido (vira 400): %v", err)
			}
		})
	}
}

func TestAcoesDoUsuario_PaginaAtravessaDiasEParaCedo(t *testing.T) {
	d14, d13, d12 := dia(2026, 12, 14), dia(2026, 12, 13), dia(2026, 12, 12)
	leitura := &leituraCassandraFake{porDia: map[time.Time][]dominio.Registro{
		d14: {registro("a", d14.Add(3*time.Hour)), registro("b", d14.Add(time.Hour))},
		d13: {registro("c", d13.Add(5*time.Hour)), registro("d", d13.Add(2*time.Hour))},
		d12: {registro("e", d12.Add(time.Hour))},
	}}
	c := NovaConsultaCassandra(leitura)
	f := dominio.Filtro{De: d12, Ate: dia(2026, 12, 15), Pagina: 2, Limite: 2}

	itens, err := c.AcoesDoUsuario(context.Background(), "u-1", f)
	if err != nil {
		t.Fatal(err)
	}
	// Página 2 de 2 em 2: pula "a" e "b" (14/12), entrega "c" e "d" (13/12).
	if len(itens) != 2 || itens[0].ID != "c" || itens[1].ID != "d" {
		t.Fatalf("itens = %+v, queria c e d", itens)
	}
	// A página encheu no dia 13: o dia 12 nem é lido.
	if leitura.lidosTotal != 4 {
		t.Fatalf("registros lidos = %d, queria 4 (parar quando a página enche)", leitura.lidosTotal)
	}
}

func TestHistoricoCassandra_EscopoEFiltros(t *testing.T) {
	plataforma := registro("p", dia(2026, 12, 1))
	doA := registro("a1", dia(2026, 12, 2))
	doA.MunicipioID, doA.Acao = "m-a", "solicitacao.criada"
	doA2 := registro("a2", dia(2026, 12, 3))
	doA2.MunicipioID, doA2.Acao = "m-a", "solicitacao.aprovada"
	doB := registro("b1", dia(2026, 12, 4))
	doB.MunicipioID = "m-b"

	leitura := &leituraCassandraFake{historico: []dominio.Registro{plataforma, doA, doA2, doB}}
	c := NovaConsultaCassandra(leitura)
	ctx := context.Background()

	itens, err := c.Historico(ctx, "solicitacao", "s-1", dominio.Filtro{Escopo: dominio.Escopo{MunicipioID: "m-a"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(itens) != 2 || itens[0].ID != "a1" || itens[1].ID != "a2" {
		t.Fatalf("escopo m-a deveria ver só a1 e a2, veio %+v", itens)
	}

	itens, _ = c.Historico(ctx, "solicitacao", "s-1",
		dominio.Filtro{Escopo: dominio.Escopo{MunicipioID: "m-a"}, Acao: "solicitacao.aprovada"})
	if len(itens) != 1 || itens[0].ID != "a2" {
		t.Fatalf("filtro por ação deveria trazer só a2, veio %+v", itens)
	}

	itens, _ = c.Historico(ctx, "solicitacao", "s-1", dominio.Filtro{Escopo: dominio.Escopo{Plataforma: true}})
	if len(itens) != 1 || itens[0].ID != "p" {
		t.Fatalf("escopo plataforma deveria ver só p, veio %+v", itens)
	}

	if _, err := c.Historico(ctx, "solicitacao", "s-1", dominio.Filtro{}); !errors.Is(err, dominio.ErrFiltroInvalido) {
		t.Fatalf("sem escopo deveria ser inválido, veio %v", err)
	}
}
