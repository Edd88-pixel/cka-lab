package main

import (
	"errors"
	"fmt"
	"os"
	"slices"
)

// Une demande peut attendre une confirmation aussi longtemps que nécessaire.
// Ne pas immobiliser le suivi ou les autres terminaux pendant la saisie.
type request struct {
	lab
	guard *os.File
	s     *state
	live  []string
	op    string
}

func (r *request) close() {
	if r.guard != nil {
		r.guard.Close()
		r.guard = nil
	}
}

// Le numéro de génération persistant change même si une nouvelle session
// s'ouvre et se ferme avant la réponse.
func (l lab) revision() ([4]string, error) {
	var revision [4]string
	for i, path := range []string{l.path("state.json"), l.path("auto"), l.path("generation"), l.shared("current")} {
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return revision, err
		}
		revision[i] = digest(data)
	}
	return revision, nil
}

func (r *request) confirm(action string) (bool, error) {
	before, err := r.revision()
	if err != nil {
		return false, err
	}
	r.close()
	if !r.ask(action) {
		return false, nil
	}

	var root string
	root, r.guard, err = workspace(r.ctx)
	if err != nil {
		return false, err
	}
	stale := fmt.Errorf("profil ou sessions modifiés pendant la confirmation, opération annulée. Vérifier cka --profile %s status", r.profile())
	if root != r.shared() {
		return false, stale
	}
	// Vérifier aussi qu'aucun autre profil ne s'est ouvert avant un reset.
	if _, err = selectLab(r.ctx, root, r.profile(), r.op); err != nil {
		return false, err
	}
	now, err := r.revision()
	if err != nil {
		return false, err
	}
	current, err := r.active()
	if err != nil {
		return false, err
	}
	if now != before || !slices.Equal(current, r.live) {
		return false, stale
	}
	fresh, err := r.load()
	if err != nil {
		return false, err
	}
	*r.s = *fresh
	if r.op == "restore" {
		return true, r.ctx.Err()
	}
	if _, err = r.inspect(r.s); err != nil {
		return false, err
	}
	return true, r.ctx.Err()
}
