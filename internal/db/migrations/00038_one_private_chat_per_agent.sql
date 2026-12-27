-- +goose Up
UPDATE conversations c
SET subject_kind = 'home', agent_id = NULL
FROM (
  SELECT id, row_number() OVER (PARTITION BY owner_kind, owner_id, agent_id ORDER BY last_message_at DESC, id DESC) AS place
  FROM conversations
  WHERE visibility = 'private' AND subject_kind = 'agent' AND agent_id IS NOT NULL
) ranked
WHERE c.id = ranked.id AND ranked.place > 1;

UPDATE conversations SET responder_id = agent_id
WHERE visibility = 'private' AND subject_kind = 'agent' AND agent_id IS NOT NULL;

CREATE UNIQUE INDEX conversations_private_agent_key ON conversations USING btree (owner_kind, owner_id, agent_id)
WHERE ((visibility = 'private'::text) AND (subject_kind = 'agent'::text) AND (agent_id IS NOT NULL));
