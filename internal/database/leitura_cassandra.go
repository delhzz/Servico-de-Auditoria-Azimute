package database

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	gocql "github.com/apache/cassandra-gocql-driver/v2"

	"api-auditoria/internal/dominio"
	"api-auditoria/internal/service"
)

var _ service.LeituraCassandra = (*LeituraCassandra)(nil)

// LeituraCassandra é o lado de LEITURA no Cassandra. Só responde às perguntas
// para as quais as tabelas foram modeladas (a chave de partição é sempre
// informada): a linha do tempo de uma entidade e as ações de um usuário num dia.
type LeituraCassandra struct {
	sessao *gocql.Session
}

func NovaLeituraCassandra(sessao *gocql.Session) *LeituraCassandra {
	return &LeituraCassandra{sessao: sessao}
}

const colunasLidas = `id, acao, entidade, entidade_id, usuario_id, tipo_usuario, municipio_id,
  ocorrido_em, motivo, origem, requisicao_id, dados, alertas, recebido_em`

// Período aberto: sem "de", desde sempre; sem "ate", até um futuro distante.
var (
	inicioDosTempos = time.Unix(0, 0).UTC()
	fimDosTempos    = time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)
)

// PercorrerHistorico entrega a linha do tempo da entidade, do mais antigo ao
// mais novo, a visitar, até ela devolver false ou os registros acabarem.
func (l *LeituraCassandra) PercorrerHistorico(ctx context.Context, entidade, entidadeID string,
	de, ate time.Time, visitar func(dominio.Registro) bool) error {
	de, ate = periodo(de, ate)
	consulta := l.sessao.Query(`SELECT `+colunasLidas+` FROM entity_history
WHERE entidade = ? AND entidade_id = ? AND ocorrido_em >= ? AND ocorrido_em < ?`,
		entidade, entidadeID, de, ate)
	_, err := percorrer(ctx, consulta, visitar)
	if err != nil {
		return fmt.Errorf("cassandra: ler linha do tempo: %w", err)
	}
	return nil
}

// PercorrerAcoesDoDia entrega as ações do usuário num dia (UTC), da mais nova
// para a mais antiga. Devolve false se visitar pediu para parar.
func (l *LeituraCassandra) PercorrerAcoesDoDia(ctx context.Context, usuarioID string, dia, de, ate time.Time,
	visitar func(dominio.Registro) bool) (bool, error) {
	de, ate = periodo(de, ate)
	consulta := l.sessao.Query(`SELECT `+colunasLidas+` FROM user_actions
WHERE usuario_id = ? AND dia = ? AND ocorrido_em >= ? AND ocorrido_em < ?`,
		usuarioID, dia.UTC(), de, ate)
	continuar, err := percorrer(ctx, consulta, visitar)
	if err != nil {
		return false, fmt.Errorf("cassandra: ler ações do usuário: %w", err)
	}
	return continuar, nil
}

func periodo(de, ate time.Time) (time.Time, time.Time) {
	if de.IsZero() {
		de = inicioDosTempos
	}
	if ate.IsZero() {
		ate = fimDosTempos
	}
	return de.UTC(), ate.UTC()
}

// percorrer lê a consulta em páginas (o driver busca as próximas sozinho) e
// para assim que visitar devolver false.
func percorrer(ctx context.Context, consulta *gocql.Query, visitar func(dominio.Registro) bool) (bool, error) {
	scanner := consulta.PageSize(500).IterContext(ctx).Scanner()
	for scanner.Next() {
		var r dominio.Registro
		var dados string
		if err := scanner.Scan(&r.ID, &r.Acao, &r.Entidade, &r.EntidadeID, &r.UsuarioID, &r.TipoUsuario,
			&r.MunicipioID, &r.OcorridoEm, &r.Motivo, &r.Origem, &r.RequisicaoID, &dados, &r.Alertas,
			&r.RecebidoEm); err != nil {
			_ = scanner.Err() // fecha o iterador
			return false, err
		}
		if dados != "" {
			r.Dados = json.RawMessage(dados)
		}
		if !visitar(r) {
			return false, scanner.Err() // Err também fecha o iterador
		}
	}
	return true, scanner.Err()
}
