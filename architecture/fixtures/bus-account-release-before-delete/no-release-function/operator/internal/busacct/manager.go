package busacct

func (m *Manager) DeleteNamespace(ctx context.Context, namespace string) error {
	nc, err := m.systemLocked(ctx)
	if err != nil {
		return err
	}
	if err = auth.ReleaseStorage(nc, 10*time.Second, seed, namespace); err != nil {
		return err
	}
	if err = auth.Delete(nc, 10*time.Second, pub); err != nil {
		return err
	}
	return nil
}
