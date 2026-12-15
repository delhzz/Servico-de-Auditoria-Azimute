package handlers

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"api-auditoria/internal/dominio"
)

type consultaCassandraFake struct {
	ultimoUsuario string
	ultimoFiltro  dominio.Filtro
	chamadas      int
}

func (c *consultaCassandraFake) Historico(_ context.Context, _, _ string, f dominio.Filtro) ([]dominio.Registro, error) {
	c.chamadas++
	c.ultimoFiltro = f
	return nil, nil
}

func (c *consultaCassandraFake) AcoesDoUsuario(_ context.Context, usuarioID string, f dominio.Filtro) ([]dominio.Registro, error) {
	c.chamadas++
	c.ultimoUsuario, c.ultimoFiltro = usuarioID, f
	return nil, nil
}

func TestAPICassandra_Rotas(t *testing.T) {
	logMudo := slog.New(slog.NewTextHandler(io.Discard, nil))
	bearer := "Bearer " + tokenDeTeste

	casos := []struct {
		nome        string
		caminho     string
		autorizacao string
		queroStatus int
	}{
		{"ações sem token", "/api/v1/usuarios/u-1/acoes", "", http.StatusUnauthorized},
		{"ações sem escopo é ok", "/api/v1/usuarios/u-1/acoes", bearer, http.StatusOK},
		{"ações com datas", "/api/v1/usuarios/u-1/acoes?de=2026-12-01&ate=2026-12-15", bearer, http.StatusOK},
		{"ações com data ruim", "/api/v1/usuarios/u-1/acoes?de=01/12/2026", bearer, http.StatusBadRequest},
		{"histórico exige escopo", "/api/v1/entidades/solicitacao/s-1/historico", bearer, http.StatusBadRequest},
		{"histórico com escopo", "/api/v1/entidades/solicitacao/s-1/historico?escopo=plataforma", bearer, http.StatusOK},
		{"rota do Mongo não existe aqui", "/api/v1/auditoria?escopo=plataforma", bearer, http.StatusNotFound},
		{"healthz aberta", "/healthz", "", http.StatusOK},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			api := NovaAPICassandra(&consultaCassandraFake{}, tokenDeTeste, logMudo)
			if status := chamar(t, api, c.caminho, c.autorizacao); status != c.queroStatus {
				t.Fatalf("status = %d, queria %d", status, c.queroStatus)
			}
		})
	}
}

func TestAPICassandra_AteComDataIncluiODiaInteiro(t *testing.T) {
	logMudo := slog.New(slog.NewTextHandler(io.Discard, nil))
	consulta := &consultaCassandraFake{}
	api := NovaAPICassandra(consulta, tokenDeTeste, logMudo)

	chamar(t, api, "/api/v1/usuarios/u-1/acoes?de=2026-12-01&ate=2026-12-15&pagina=2&limite=10", "Bearer "+tokenDeTeste)

	f := consulta.ultimoFiltro
	if consulta.ultimoUsuario != "u-1" {
		t.Fatalf("usuário = %q", consulta.ultimoUsuario)
	}
	if !f.De.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) || !f.Ate.Equal(time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("período = [%v, %v), queria [01/12, 16/12)", f.De, f.Ate)
	}
	if f.Pagina != 2 || f.Limite != 10 {
		t.Fatalf("página/limite = %d/%d", f.Pagina, f.Limite)
	}
}
