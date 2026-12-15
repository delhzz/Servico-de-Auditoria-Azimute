package database

import (
	"strings"
	"testing"

	"api-auditoria/schema"
)

func TestComandosDoSchema_ArquivoReal(t *testing.T) {
	comandos, err := ComandosDoSchema(schema.Cassandra, "auditoria", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(comandos) != 3 {
		t.Fatalf("comandos = %d, queria 3 (keyspace + entity_history + user_actions)", len(comandos))
	}
	for _, c := range comandos {
		if strings.Contains(c, "--") || strings.Contains(c, ";") {
			t.Fatalf("comentário ou ';' sobrou no comando: %q", c)
		}
		if !strings.Contains(c, "IF NOT EXISTS") {
			t.Fatalf("todo comando precisa ser idempotente: %q", c)
		}
	}
}

func TestComandosDoSchema_KeyspaceEReplicacao(t *testing.T) {
	comandos, err := ComandosDoSchema(schema.Cassandra, "auditoria_stg",
		"{'class': 'NetworkTopologyStrategy', 'dc1': 3}")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(comandos[0], "EXISTS auditoria_stg") ||
		!strings.Contains(comandos[0], "'NetworkTopologyStrategy', 'dc1': 3") ||
		strings.Contains(comandos[0], "SimpleStrategy") {
		t.Fatalf("keyspace/replicação não trocados: %q", comandos[0])
	}
	for _, c := range comandos[1:] {
		if !strings.Contains(c, "auditoria_stg.") {
			t.Fatalf("tabela fora do keyspace configurado: %q", c)
		}
	}
}

func TestComandosDoSchema_RecusaValoresPerigosos(t *testing.T) {
	if _, err := ComandosDoSchema(schema.Cassandra, "auditoria; DROP KEYSPACE x", ""); err == nil {
		t.Fatal("keyspace com CQL embutido deveria ser recusado")
	}
	if _, err := ComandosDoSchema(schema.Cassandra, "auditoria", "{'class': 'SimpleStrategy'}; DROP TABLE x"); err == nil {
		t.Fatal("replicação com ';' deveria ser recusada")
	}
}
