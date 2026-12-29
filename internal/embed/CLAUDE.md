# internal/embed

The client of `stratus-embed`, the helper process that runs every model
(SigLIP's two towers, YuNet, SFace). **Inference is not in this binary**:
in Go it is cgo or toys, and a helper keeps ours static (principle 5, as
ffmpeg).

- `build/embed` is ONNX Runtime's minimal build, statically linked against
  the operators in `ops.config`, 9 MB, around a `main.cc` that decides
  nothing: a tensor in on stdin, every output of the graph out.
- **One process per model**, started by the first call, stopped ten minutes
  after the last.
- **A call is waited for two minutes** (#678), then the process is killed and
  the answer is `ErrUnavailable`, which the passes already put off. A hung
  helper used to hold the one goroutine every background pass shares.
- **A thread per CPU the server may use** (#669), as `STRATUS_EMBED_THREADS`
  from `GOMAXPROCS`; one already in the environment is left alone.
- **The model is mapped, never loaded** (`.ort`,
  `use_ort_model_bytes_for_initializers`, prepacking off): the 290 MB text
  tower costs 3 MB of anonymous memory, which is what fits a 512 MB machine.
- **Models are release assets fetched on first use** into `<data>/models/`
  by `embed.Lazy`, checked against the SHA-256 the binary carries;
  `ErrFetching` meanwhile. SigLIP is 348 MB, the faces bundle 36 MB.
  `STRATUS_EMBED_MODEL` is the door for an install with no route out.
- **Quantisation** (`build/embed/model`): the vision tower is static int8
  calibrated on 64 photographs (0.79); the text tower is dynamic int8 except
  `layers.0/mlp/fc2`, kept fp32 or Spanish falls to 0.73. Two runs give equal
  vectors and not equal bytes, so the asset is what is pinned.
  `media-tools.yml` holds the amd64 helper to the same vectors.
- **The face models are fp32, as OpenCV ships them** (#519): int8 SFace fell
  as low as 0.82 of the float vector. Nobody says what SFace was trained on
  (opencv_zoo#313); weighed and accepted for a single-user install, and the
  bundle's `NOTICE` says it.
