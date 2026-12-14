package nats

// PutLimits writes the limits of the Moot that owns the namespace.
func (b BudgetKV) PutLimits(_ context.Context, namespace string, l bus.MootBudgetLimits) error {
	kv, err := b.open()
	if err != nil {
		return err
	}
	data, err := json.Marshal(l)
	if err != nil {
		return err
	}
	_, err = kv.Put(bus.MootBudgetLimitsKey(namespace), data)
	return err
}

// DeleteLimits removes the limits key: the Moot has no budget, so nothing is limited. A missing key or bucket
// is not an error.
func (b BudgetKV) DeleteLimits(_ context.Context, namespace string) error {
	return b.delete(bus.MootBudgetLimitsKey(namespace))
}

// Used reads the use of the namespace's Moot in the current window, and false when the meter has counted
// nothing yet.
func (b BudgetKV) Used(_ context.Context, namespace string) (bus.MootBudgetUsed, bool, error) {
	kv, err := b.open()
	if errors.Is(err, errBudgetBucketMissing) {
		return bus.MootBudgetUsed{}, false, nil
	}
	if err != nil {
		return bus.MootBudgetUsed{}, false, err
	}
	entry, err := kv.Get(bus.MootBudgetUsedKey(namespace))
	if errors.Is(err, nats.ErrKeyNotFound) {
		return bus.MootBudgetUsed{}, false, nil
	}
	if err != nil {
		return bus.MootBudgetUsed{}, false, err
	}
	var used bus.MootBudgetUsed
	if err := json.Unmarshal(entry.Value(), &used); err != nil {
		return bus.MootBudgetUsed{}, false, fmt.Errorf("the used record of %s: %w", namespace, err)
	}
	return used, true, nil
}

func (b BudgetKV) PutUsed(_ context.Context, namespace string, u bus.MootBudgetUsed) error {
	kv, err := b.bucket()
	if err != nil {
		return err
	}
	_, err = kv.Put(bus.MootBudgetUsedKey(namespace), nil)
	return err
}
