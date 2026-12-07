"""AWS Glue's script for the zz-month job (D52, D53).

Glue runs a script file, not a module; the zugzwang package arrives as
scripts/zugzwang.zip through --extra-py-files.
"""

import sys

from zugzwang.month import main

sys.exit(main())
