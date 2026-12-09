package envvars

import (
	"fmt"
	"strings"
)

func notAboveKeyError(line int) error {
	return fmt.Errorf("Line %d: a \"# coolify:\" line must be directly above a KEY=value line.", line)
}

func directiveWithoutFlagsError(line int) error {
	return fmt.Errorf("Line %d: the \"# coolify:\" line has no flags.", line)
}

func unknownFlagError(line int, name string, allowed []string) error {
	return fmt.Errorf("Line %d: unknown flag %q. Allowed flags: %s.", line, name, strings.Join(allowed, ", "))
}

func flagValueError(line int, name string) error {
	return fmt.Errorf("Line %d: the value of %q must be true or false.", line, name)
}
