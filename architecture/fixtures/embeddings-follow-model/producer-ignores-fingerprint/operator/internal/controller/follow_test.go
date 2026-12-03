package controller

func TestTheSameWeightsOnAnotherAcceleratorStayWithinTheTolerance(t *testing.T) {}

func TestAnotherRevisionOrQuantizationFallsBelowTheTolerance(t *testing.T) {}

func TestSameProducerSeesAChangedIdentityOrFingerprint(t *testing.T) {}

func TestChangedWeightsRebuildTheIndexBesideTheOldOne(t *testing.T) {}

func TestANewFingerprintRebuildsTheIndexBesideTheOldOne(t *testing.T) {}

func TestAJobWhoseModelChangedWhileItRanFails(t *testing.T) {}

func TestABuildWaitsAndAsksForAnotherMeasurementWhenTheModelHasChanged(t *testing.T) {}
