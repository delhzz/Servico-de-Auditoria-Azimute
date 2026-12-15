package database

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// ErrConexaoCassandra: não deu para conectar (o Cassandra ainda está subindo,
// por exemplo). Quem chama deve tentar de novo. Qualquer outro erro do
// GarantirSchema é do próprio CQL (ex.: usuário sem permissão de CREATE).
var ErrConexaoCassandra = errors.New("cassandra indisponível")

var (
	// Nome de keyspace aceito pelo Cassandra (e nada que permita injetar CQL).
	nomeKeyspaceValido = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]{0,47}$`)
	criarKeyspace      = regexp.MustCompile(`(?i)(CREATE\s+KEYSPACE\s+IF\s+NOT\s+EXISTS)\s+auditoria\b`)
	replicacaoDoSchema = regexp.MustCompile(`(?i)WITH\s+replication\s*=\s*\{[^}]*\}`)
)

// ComandosDoSchema transforma o arquivo CQL numa lista de comandos prontos:
// tira os comentários, separa por ";", troca o keyspace "auditoria" pelo
// configurado e, se replicacao vier preenchida, troca a replicação do keyspace
// (ex.: "{'class': 'NetworkTopologyStrategy', 'dc1': 3}" em produção).
func ComandosDoSchema(cql, keyspace, replicacao string) ([]string, error) {
	if !nomeKeyspaceValido.MatchString(keyspace) {
		return nil, fmt.Errorf("CASSANDRA_KEYSPACE inválido: %q", keyspace)
	}
	replicacao = strings.TrimSpace(replicacao)
	if replicacao != "" && (!strings.HasPrefix(replicacao, "{") || !strings.HasSuffix(replicacao, "}") ||
		strings.ContainsAny(replicacao, ";")) {
		return nil, errors.New("CASSANDRA_REPLICACAO deve ser um mapa CQL, ex.: {'class': 'SimpleStrategy', 'replication_factor': 1}")
	}

	var linhas []string
	for linha := range strings.SplitSeq(cql, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(linha), "--") {
			linhas = append(linhas, linha)
		}
	}

	var comandos []string
	for comando := range strings.SplitSeq(strings.Join(linhas, "\n"), ";") {
		comando = strings.TrimSpace(comando)
		if comando == "" {
			continue
		}
		comando = criarKeyspace.ReplaceAllString(comando, "${1} "+keyspace)
		comando = strings.ReplaceAll(comando, "auditoria.", keyspace+".")
		if replicacao != "" {
			comando = replicacaoDoSchema.ReplaceAllLiteralString(comando, "WITH replication = "+replicacao)
		}
		comandos = append(comandos, comando)
	}
	if len(comandos) == 0 {
		return nil, errors.New("schema do cassandra vazio")
	}
	return comandos, nil
}

// GarantirSchema conecta SEM keyspace (ele pode ainda não existir) e roda os
// comandos. Todos são "IF NOT EXISTS": rodar de novo não muda nada.
//
// Atenção: dois processos criando a MESMA tabela ao mesmo tempo podem deixar o
// Cassandra com esquemas divergentes. Dentro do serviço isso é serializado
// (uma vez por processo); com várias réplicas, suba uma primeiro.
func GarantirSchema(ctx context.Context, cfg ConfigCassandra, comandos []string) error {
	cluster := novoCluster(cfg)
	cluster.Keyspace = ""
	cluster.Timeout = 30 * time.Second // DDL é mais lento que leitura/escrita

	sessao, err := cluster.CreateSession()
	if err != nil {
		return fmt.Errorf("%w: %v: %w", ErrConexaoCassandra, cfg.Hosts, err)
	}
	defer sessao.Close()

	for _, comando := range comandos {
		if err := sessao.Query(comando).ExecContext(ctx); err != nil {
			primeiraLinha, _, _ := strings.Cut(comando, "\n")
			return fmt.Errorf("cassandra: criar schema (%s): %w", primeiraLinha, err)
		}
	}
	return nil
}
