package service

import (
	"context"
	"fmt"
	"time"

	"api-auditoria/internal/dominio"
)

// LeituraCassandra é a porta de leitura quando o Mongo está desligado. Os
// métodos "percorrem" em vez de devolver listas: a paginação e os filtros que
// a tabela não sabe fazer ficam aqui, e a leitura para assim que a página
// enche.
type LeituraCassandra interface {
	PercorrerHistorico(ctx context.Context, entidade, entidadeID string, de, ate time.Time,
		visitar func(dominio.Registro) bool) error
	PercorrerAcoesDoDia(ctx context.Context, usuarioID string, dia, de, ate time.Time,
		visitar func(dominio.Registro) bool) (bool, error)
}

const (
	// PeriodoPadraoAcoes: sem "de", a consulta de ações cobre os últimos 30 dias.
	PeriodoPadraoAcoes = 30 * 24 * time.Hour
	// PeriodoMaximoAcoes: uma chamada cobre no máximo 90 dias (um dia = uma
	// partição lida). Histórico mais longo: várias chamadas, período a período.
	PeriodoMaximoAcoes = 90 * 24 * time.Hour
	// deslocamentoMaximo: no Cassandra, pular N registros é LER N registros.
	// Mais fundo que isso, peça um período menor.
	deslocamentoMaximo = 10_000
)

// ConsultaCassandra responde às duas perguntas que as tabelas do Cassandra
// sabem responder: a linha do tempo de uma entidade e as ações de um usuário.
type ConsultaCassandra struct {
	leitura LeituraCassandra
	agora   func() time.Time // trocável no teste
}

func NovaConsultaCassandra(leitura LeituraCassandra) *ConsultaCassandra {
	return &ConsultaCassandra{leitura: leitura, agora: time.Now}
}

// Historico devolve a linha do tempo da entidade, do mais antigo ao mais novo,
// dentro do escopo pedido. Os filtros opcionais (usuário, ação, alerta) e o
// escopo são aplicados aqui, registro a registro.
func (c *ConsultaCassandra) Historico(ctx context.Context, entidade, entidadeID string, f dominio.Filtro) ([]dominio.Registro, error) {
	if entidade == "" || entidadeID == "" {
		return nil, fmt.Errorf("%w: entidade e id são obrigatórios", dominio.ErrFiltroInvalido)
	}
	f, err := normalizar(f)
	if err != nil {
		return nil, err
	}
	p, err := novaPagina(f)
	if err != nil {
		return nil, err
	}
	err = c.leitura.PercorrerHistorico(ctx, entidade, entidadeID, f.De, f.Ate, func(r dominio.Registro) bool {
		if !f.Escopo.Pertence(r) ||
			(f.UsuarioID != "" && r.UsuarioID != f.UsuarioID) ||
			(f.Acao != "" && r.Acao != f.Acao) ||
			(f.ComAlerta && len(r.Alertas) == 0) {
			return true // não entra, mas a leitura continua
		}
		return p.adicionar(r)
	})
	if err != nil {
		return nil, err
	}
	return p.itens, nil
}

// AcoesDoUsuario devolve o que o usuário fez no período, da ação mais nova
// para a mais antiga, SEM recorte de município: quem pode ver isso é decidido
// no gerenciador, antes de chamar esta API.
//
// Período: [de, ate). Sem "ate", até agora; sem "de", os 30 dias antes de
// "ate". No máximo 90 dias por chamada.
func (c *ConsultaCassandra) AcoesDoUsuario(ctx context.Context, usuarioID string, f dominio.Filtro) ([]dominio.Registro, error) {
	if usuarioID == "" || len(usuarioID) > 200 {
		return nil, fmt.Errorf("%w: usuario_id obrigatório (até 200 caracteres)", dominio.ErrFiltroInvalido)
	}
	if f.Ate.IsZero() {
		f.Ate = c.agora()
	}
	if f.De.IsZero() {
		f.De = f.Ate.Add(-PeriodoPadraoAcoes)
	}
	f, err := normalizarPaginacao(f)
	if err != nil {
		return nil, err
	}
	if f.Ate.Sub(f.De) > PeriodoMaximoAcoes {
		return nil, fmt.Errorf("%w: o período vai até %d dias por chamada", dominio.ErrFiltroInvalido,
			int(PeriodoMaximoAcoes.Hours()/24))
	}
	p, err := novaPagina(f)
	if err != nil {
		return nil, err
	}

	// Uma partição por dia (UTC): do dia de "ate" para trás, até o dia de "de".
	primeiroDia := diaUTC(f.De)
	for dia := diaUTC(f.Ate.Add(-time.Nanosecond)); !dia.Before(primeiroDia); dia = dia.AddDate(0, 0, -1) {
		continuar, err := c.leitura.PercorrerAcoesDoDia(ctx, usuarioID, dia, f.De, f.Ate, p.adicionar)
		if err != nil {
			return nil, err
		}
		if !continuar {
			break
		}
	}
	return p.itens, nil
}

func diaUTC(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// pagina junta os registros de UMA página enquanto a leitura avança.
type pagina struct {
	pular  int
	limite int
	itens  []dominio.Registro
}

func novaPagina(f dominio.Filtro) (*pagina, error) {
	pular := (f.Pagina - 1) * f.Limite
	if pular > deslocamentoMaximo {
		return nil, fmt.Errorf("%w: página funda demais; peça um período menor", dominio.ErrFiltroInvalido)
	}
	return &pagina{pular: pular, limite: f.Limite, itens: make([]dominio.Registro, 0, f.Limite)}, nil
}

// adicionar devolve false quando a página encheu (a leitura pode parar).
func (p *pagina) adicionar(r dominio.Registro) bool {
	if p.pular > 0 {
		p.pular--
		return true
	}
	p.itens = append(p.itens, r)
	return len(p.itens) < p.limite
}
