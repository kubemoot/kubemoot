# Every RAGSource whose recorded index no longer matches its EmbeddingModel, one line each, naming the
# namespace, the RAGSource and the first part that differs. The comparison is the operator's own
# (sameProducer in ragsource_index.go): the model name, the server, the identity and the fingerprint. A part
# either side does not know is not a difference, and fingerprints of different probe sets are not compared.
# A RAGSource whose build beside the index matches is rebuilding, which is the rule working, not a violation.
# Inputs (--slurpfile): sources and models, the `kubectl get -o json` lists of RAGSources and EmbeddingModels.
# Prints nothing when every index follows its model.
def known($a; $b): ($a // "") != "" and ($b // "") != "";
def sameField($a; $b): (known($a; $b) | not) or $a == $b;
def identityDiffers($a; $b):
  ($a != null and $b != null)
  and ([("sourceKind", "repo", "revision", "digest", "quantization", "format") as $k | sameField($a[$k]; $b[$k])] | all | not);
def fingerprintDiffers($a; $b):
  ($a != null and $b != null and $a.probeSet == $b.probeSet) and $a.id != $b.id;
# What differs between a recorded index and the model that serves now, "" when nothing does.
def difference($idx; $em):
  if known($idx.model; $em.spec.model) and $idx.model != $em.spec.model then "model \($idx.model) is now \($em.spec.model)"
  elif known($idx.server; $em.status.boundServer) and $idx.server != $em.status.boundServer then "server \($idx.server) is now \($em.status.boundServer)"
  elif identityDiffers($idx.identity; $em.status.identity) then "identity of the weights changed"
  elif fingerprintDiffers($idx.fingerprint; $em.status.fingerprint) then "fingerprint \($idx.fingerprint.id) is now \($em.status.fingerprint.id)"
  else "" end;
($models[0].items // []) as $models
| ($sources[0].items // [])[]
| select(.status.index != null)
| . as $rs
| (([$models[] | select(.metadata.name == $rs.spec.embeddingModelRef and .metadata.namespace == $rs.metadata.namespace)] | first)
   // ([$models[] | select(.metadata.name == $rs.spec.embeddingModelRef)] | first)) as $em
| select($em != null)
| difference($rs.status.index; $em) as $why
| select($why != "")
| select(($rs.status.building == null) or (difference($rs.status.building; $em) != ""))
| "\($rs.metadata.namespace)/\($rs.metadata.name): its index no longer follows EmbeddingModel \($em.metadata.name) and no rebuild matches it: \($why)"
