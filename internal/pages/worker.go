package pages

import (
	"encoding/gob"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime/debug"
	"runtime/metrics"
	"time"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination"
)

const workerArg = "--internal-page-worker"
const workerMemoryLimit = 1536 << 20
const overBudgetExit = 75

type reply struct {
	Result Result
	Error  string
}

// Worker owns one reusable child. Only the parent walks the tree and owns
// the inventory, so losing a decoder cannot lose completed files.
type Worker struct {
	exe      string
	settings pagination.Settings
	cmd      *exec.Cmd
	input    io.WriteCloser
	request  *gob.Encoder
	response *gob.Decoder
	used     bool
}

func NewWorker(settings pagination.Settings) (*Worker, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	w := &Worker{exe: exe, settings: settings}
	if err := w.start(); err != nil {
		return nil, err
	}
	return w, nil
}

func (w *Worker) start() error {
	cmd := exec.Command(w.exe, workerArg)
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return err
	}
	if err := cmd.Start(); err != nil {
		in.Close()
		out.Close()
		return err
	}
	w.cmd, w.input, w.used = cmd, in, false
	w.request, w.response = gob.NewEncoder(in), gob.NewDecoder(out)
	var ready bool
	if err = w.request.Encode(w.settings); err == nil {
		err = w.response.Decode(&ready)
	}
	if err != nil || !ready {
		w.Close()
		return fmt.Errorf("page worker could not initialize: %v", err)
	}
	return nil
}

func (w *Worker) Close() error {
	if w.cmd == nil {
		return nil
	}
	w.input.Close()
	err := w.cmd.Wait()
	w.cmd, w.input, w.request, w.response = nil, nil, nil, nil
	return err
}

func (w *Worker) Count(path string) (Result, error) {
	if w.cmd == nil {
		if err := w.start(); err != nil {
			return unclassified(path), err
		}
	}
	// A reused decoder can retain memory from earlier files. Give the
	// current file one clean worker if that process dies without a reply.
	reused := w.used
	result, err := w.count(path)
	if reused && w.cmd == nil {
		if restartErr := w.start(); restartErr != nil {
			return result, fmt.Errorf("%v; restart: %w", err, restartErr)
		}
		return w.count(path)
	}
	return result, err
}

func (w *Worker) count(path string) (Result, error) {
	var response reply
	err := w.request.Encode(path)
	if err == nil {
		err = w.response.Decode(&response)
	}
	if err != nil {
		exit := w.Close()
		var status *exec.ExitError
		if errors.As(exit, &status) && status.ExitCode() == overBudgetExit {
			return unclassified(path), fmt.Errorf("page layout exceeded dirstat's %d MiB worker memory budget", workerMemoryLimit>>20)
		}
		if exit != nil {
			err = exit
		}
		return unclassified(path), fmt.Errorf("page worker stopped during layout: %w", err)
	}
	w.used = true
	if response.Error != "" {
		return response.Result, errors.New(response.Error)
	}
	return response.Result, nil
}

// DispatchWorker runs the private worker entry point in this same executable.
func DispatchWorker() {
	if len(os.Args) != 2 || os.Args[1] != workerArg {
		return
	}
	if err := serveWorker(os.Stdin, os.Stdout); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func serveWorker(in io.Reader, out io.Writer) error {
	dec, enc := gob.NewDecoder(in), gob.NewEncoder(out)
	var settings pagination.Settings
	if err := dec.Decode(&settings); err != nil {
		return err
	}
	counter, err := pagination.NewCounter(settings)
	if err != nil {
		return err
	}
	defer counter.Close()

	// The Go memory limit paces GC but is deliberately soft. A decoder
	// with a genuinely large live set must be stopped independently.
	limit := debug.SetMemoryLimit(-1)
	debug.SetMemoryLimit(min(limit, 768<<20))
	go watchWorkerMemory()
	if err := enc.Encode(true); err != nil {
		return err
	}
	for {
		var path string
		if err := dec.Decode(&path); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		result, err := Count(counter, path)
		response := reply{Result: result}
		if err != nil {
			response.Error = err.Error()
		}
		if err := enc.Encode(response); err != nil {
			return err
		}
	}
}

func watchWorkerMemory() {
	samples := []metrics.Sample{{Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/released:bytes"}}
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for range tick.C {
		metrics.Read(samples)
		if samples[0].Value.Uint64()-samples[1].Value.Uint64() > workerMemoryLimit {
			os.Exit(overBudgetExit)
		}
	}
}
