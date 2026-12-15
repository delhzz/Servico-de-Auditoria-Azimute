package handlers

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"api-auditoria/internal/dominio"
)

// ServicoConsultaCassandra é o que a API sobre o Cassandra precisa do service.
type ServicoConsultaCassandra interface {
	Historico(ctx context.Context, entidade, entidadeID string, f dominio.Filtro) ([]dominio.Registro, error)
	AcoesDoUsuario(ctx context.Context, usuarioID string, f dominio.Filtro) ([]dominio.Registro, error)
}

type apiCassandra struct {
	consulta ServicoConsultaCassandra
	log      *slog.Logger
}

// NovaAPICassandra devolve a API de consulta quando o Mongo está desligado.
// Tem só as rotas que as tabelas do Cassandra sabem responder; as demais
// (/auditoria e /auditoria/{id}) existem só com o Mongo.
//
// Mesmas regras da API do Mongo: interna, chamada só pela API do gerenciador,
// com o token de serviço.
func NovaAPICassandra(consulta ServicoConsultaCassandra, tokenServico string, log *slog.Logger) http.Handler {
	api := &apiCassandra{consulta: consulta, log: log}
	protegida := exigirTokenDeServico(tokenServico, log)

	rotas := http.NewServeMux()
	rotas.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		responderJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	rotas.Handle("GET /api/v1/entidades/{entidade}/{entidade_id}/historico", protegida(api.historico))
	rotas.Handle("GET /api/v1/usuarios/{usuario_id}/acoes", protegida(api.acoesDoUsuario))
	return rotas
}

// historico: GET /api/v1/entidades/solicitacao/<id>/historico?municipio_id=|escopo=plataforma
// Igual à rota do Mongo: escopo obrigatório, do mais antigo ao mais novo.
func (a *apiCassandra) historico(w http.ResponseWriter, r *http.Request) {
	filtro, err := filtroDaURL(r.URL.Query())
	if err != nil {
		responderErro(w, http.StatusBadRequest, err.Error())
		return
	}
	registros, err := a.consulta.Historico(r.Context(), r.PathValue("entidade"), r.PathValue("entidade_id"), filtro)
	responderLista(w, r, a.log, registros, err)
}

// acoesDoUsuario: GET /api/v1/usuarios/<usuario_id>/acoes?de=2026-12-01&ate=2026-12-15&pagina=&limite=
// O que o usuário fez, da ação mais nova para a mais antiga, sem recorte de
// município (quem pode ver isso é decidido no gerenciador).
//
// "de" e "ate" aceitam uma data (2026-12-01) ou data e hora RFC 3339. Uma
// data em "ate" inclui o dia inteiro. Padrão: últimos 30 dias; máximo: 90.
func (a *apiCassandra) acoesDoUsuario(w http.ResponseWriter, r *http.Request) {
	filtro, err := periodoEPaginaDaURL(r.URL.Query())
	if err != nil {
		responderErro(w, http.StatusBadRequest, err.Error())
		return
	}
	registros, err := a.consulta.AcoesDoUsuario(r.Context(), r.PathValue("usuario_id"), filtro)
	responderLista(w, r, a.log, registros, err)
}

func periodoEPaginaDaURL(q url.Values) (dominio.Filtro, error) {
	var f dominio.Filtro
	var err error
	if f.Pagina, err = inteiroOpcional(q, "pagina"); err != nil {
		return f, err
	}
	if f.Limite, err = inteiroOpcional(q, "limite"); err != nil {
		return f, err
	}
	if f.De, err = dataOuDiaOpcional(q, "de", false); err != nil {
		return f, err
	}
	if f.Ate, err = dataOuDiaOpcional(q, "ate", true); err != nil {
		return f, err
	}
	return f, nil
}

// dataOuDiaOpcional aceita "2026-12-01" (meia-noite UTC) ou RFC 3339. Com
// fimDoDia, uma data sem hora vira a meia-noite do dia SEGUINTE: como "ate"
// é exclusivo, o dia informado entra inteiro.
func dataOuDiaOpcional(q url.Values, chave string, fimDoDia bool) (time.Time, error) {
	texto := q.Get(chave)
	if texto == "" {
		return time.Time{}, nil
	}
	if dia, err := time.Parse(time.DateOnly, texto); err == nil {
		if fimDoDia {
			dia = dia.AddDate(0, 0, 1)
		}
		return dia, nil
	}
	if t, err := time.Parse(time.RFC3339, texto); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("%s deve ser uma data (2026-12-01) ou data e hora RFC 3339 (2026-12-01T00:00:00Z)", chave)
}
