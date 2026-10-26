package analyzer

import (
	"fmt"
	"go/types"
	"sort"

	"github.com/plystra/data/declaration"
)

func (a *analysis) validateImportedPlanAccess() {
	models := make(map[string]declaration.Model, len(a.result.Roots))
	invalidRoots := make(map[string]bool)
	for _, root := range a.result.Roots {
		models[root.MemberID] = root.Model
	}
	for index := range a.result.Roots {
		root := &a.result.Roots[index]
		access, pending := a.pendingAccess[root.MemberID]
		if !pending {
			continue
		}
		invalid := false
		for _, diagnostic := range a.result.Diagnostics {
			invalid = invalid || diagnostic.MemberID == root.MemberID
		}
		if invalid {
			invalidRoots[root.MemberID] = true
			continue
		}
		queries, plans, err := validateAccessMethodShapes(access, root.Model, models)
		if err != nil {
			a.referenceDiagnostic(*root, CodeAccessContractMismatch, err.Error(), "Use a supported typed query or plan method and map every request and result field explicitly.", root.Symbol)
			invalidRoots[root.MemberID] = true
			continue
		}
		root.QueryMethods, root.PlanMethods = queries, plans
		a.seenRoots[root.MemberID] = *root
	}
	accepted := a.result.Roots[:0]
	for _, root := range a.result.Roots {
		if invalidRoots[root.MemberID] {
			delete(a.seenRoots, root.MemberID)
			continue
		}
		accepted = append(accepted, root)
	}
	a.result.Roots = accepted
}

func validateAccessMethodShapes(access types.Type, model declaration.Model, imports map[string]declaration.Model) ([]QueryMethod, []PlanMethod, error) {
	queries := make(map[string]declaration.Query)
	planQueries := make(map[declaration.Ref]declaration.Query)
	for _, query := range model.Queries {
		planQueries[declaration.Ref{Symbol: query.ID}] = query
		if query.Method != "" {
			queries[query.Method] = query
		}
	}
	for _, memberID := range model.Imports {
		for _, query := range imports[memberID].Queries {
			planQueries[declaration.Ref{Member: memberID, Symbol: query.ID}] = query
		}
	}
	plans := make(map[string]declaration.Plan)
	for _, plan := range model.Plans {
		if plan.Method != "" {
			plans[plan.Method] = plan
		}
	}
	iface := types.Unalias(access).(*types.Named).Underlying().(*types.Interface).Complete()
	if iface.NumMethods() == 0 {
		return nil, nil, fmt.Errorf("access Resource has no callable methods")
	}
	queryMethods := make([]QueryMethod, 0, len(queries))
	planMethods := make([]PlanMethod, 0, len(plans))
	for index := 0; index < iface.NumMethods(); index++ {
		method := iface.Method(index)
		if query, ok := queries[method.Name()]; ok {
			fact, err := validateQueryMethodShape(method, query)
			if err != nil {
				return nil, nil, fmt.Errorf("access method %q: %w", method.Name(), err)
			}
			queryMethods = append(queryMethods, fact)
			continue
		}
		plan, ok := plans[method.Name()]
		if !ok {
			return nil, nil, fmt.Errorf("access method %q has no supported query or plan", method.Name())
		}
		fact, err := validatePlanMethodShape(method, plan, planQueries)
		if err != nil {
			return nil, nil, fmt.Errorf("access method %q: %w", method.Name(), err)
		}
		planMethods = append(planMethods, fact)
	}
	sort.Slice(queryMethods, func(i, j int) bool { return queryMethods[i].Name < queryMethods[j].Name })
	sort.Slice(planMethods, func(i, j int) bool { return planMethods[i].Name < planMethods[j].Name })
	return queryMethods, planMethods, nil
}

func validatePlanMethodShape(method *types.Func, plan declaration.Plan, queries map[declaration.Ref]declaration.Query) (PlanMethod, error) {
	signature, ok := method.Type().(*types.Signature)
	if !ok || signature.Variadic() || signature.Params().Len() != 2 || signature.Results().Len() != 2 ||
		!isContextType(signature.Params().At(0).Type()) ||
		!types.Identical(types.Unalias(signature.Results().At(1).Type()), types.Universe.Lookup("error").Type()) {
		return PlanMethod{}, fmt.Errorf("expected (context.Context, Request) (Result, error) shape")
	}
	request, err := exportedStruct(signature.Params().At(1).Type())
	if err != nil {
		return PlanMethod{}, fmt.Errorf("request: %w", err)
	}
	parameters := make(map[string]accessField, len(plan.Parameters))
	for _, parameter := range plan.Parameters {
		parameters[parameter.GoField] = accessField{kind: parameter.Type}
	}
	if err := matchAccessFields(request, parameters); err != nil {
		return PlanMethod{}, fmt.Errorf("request: %w", err)
	}
	result, err := exportedStruct(signature.Results().At(0).Type())
	if err != nil {
		return PlanMethod{}, fmt.Errorf("result: %w", err)
	}
	results := make(map[string]map[string]declaration.ResultField, len(plan.Statements))
	for _, statement := range plan.Statements {
		fields := make(map[string]declaration.ResultField)
		for _, item := range queries[statement.Query].Results {
			fields[item.ID] = item
		}
		results[statement.ID] = fields
	}
	fields := make(map[string]accessField, len(plan.Outputs))
	for _, output := range plan.Outputs {
		item := results[output.Statement][output.Result]
		fields[output.GoField] = accessField{kind: item.Type, nullable: item.Nullable}
	}
	if err := matchAccessFields(result, fields); err != nil {
		return PlanMethod{}, fmt.Errorf("result: %w", err)
	}
	return PlanMethod{
		Name: method.Name(), RequestPackage: request.Obj().Pkg().Path(), RequestType: request.Obj().Name(),
		ResultPackage: result.Obj().Pkg().Path(), ResultType: result.Obj().Name(),
	}, nil
}

func validateQueryMethodShape(method *types.Func, query declaration.Query) (QueryMethod, error) {
	signature, ok := method.Type().(*types.Signature)
	if !ok || signature.Variadic() || signature.Params().Len() != 2 || signature.Results().Len() != 2 ||
		!isContextType(signature.Params().At(0).Type()) ||
		!types.Identical(types.Unalias(signature.Results().At(1).Type()), types.Universe.Lookup("error").Type()) {
		return QueryMethod{}, fmt.Errorf("expected (context.Context, Request) (Result, error) shape")
	}
	request, err := exportedStruct(signature.Params().At(1).Type())
	if err != nil {
		return QueryMethod{}, fmt.Errorf("request: %w", err)
	}
	parameters := make(map[string]accessField, len(query.Parameters))
	for _, parameter := range query.Parameters {
		parameters[parameter.GoField] = accessField{kind: parameter.Type}
	}
	if err := matchAccessFields(request, parameters); err != nil {
		return QueryMethod{}, fmt.Errorf("request: %w", err)
	}
	if query.Operation != declaration.OperationSelect && len(query.Returning) == 0 {
		if query.Cardinality != declaration.CardinalityNone ||
			!types.Identical(types.Unalias(signature.Results().At(0).Type()), types.Typ[types.Uint64]) {
			return QueryMethod{}, fmt.Errorf("mutation without RETURNING must return uint64 affected rows")
		}
		return QueryMethod{
			Name: method.Name(), Cardinality: declaration.CardinalityNone,
			RequestPackage: request.Obj().Pkg().Path(), RequestType: request.Obj().Name(),
		}, nil
	}
	result := types.Unalias(signature.Results().At(0).Type())
	var rowType types.Type
	switch query.Cardinality {
	case declaration.CardinalityExactlyOne:
		rowType = result
	case declaration.CardinalityZeroOrOne:
		pointer, ok := result.(*types.Pointer)
		if !ok {
			return QueryMethod{}, fmt.Errorf("zero-or-one query must return *Row")
		}
		rowType = pointer.Elem()
	case declaration.CardinalityMany:
		slice, ok := result.(*types.Slice)
		if !ok {
			return QueryMethod{}, fmt.Errorf("many query must return []Row")
		}
		rowType = slice.Elem()
	default:
		return QueryMethod{}, fmt.Errorf("unsupported query cardinality")
	}
	row, err := exportedStruct(rowType)
	if err != nil {
		return QueryMethod{}, fmt.Errorf("row: %w", err)
	}
	results := make(map[string]accessField, len(query.Results))
	for _, result := range query.Results {
		results[result.GoField] = accessField{kind: result.Type, nullable: result.Nullable}
	}
	if err := matchAccessFields(row, results); err != nil {
		return QueryMethod{}, fmt.Errorf("row: %w", err)
	}
	return QueryMethod{
		Name: method.Name(), Cardinality: query.Cardinality,
		RequestPackage: request.Obj().Pkg().Path(), RequestType: request.Obj().Name(),
		RowPackage: row.Obj().Pkg().Path(), RowType: row.Obj().Name(),
	}, nil
}

type accessField struct {
	kind     declaration.ScalarType
	nullable bool
}

func matchAccessFields(named *types.Named, expected map[string]accessField) error {
	fields := named.Underlying().(*types.Struct)
	if fields.NumFields() != len(expected) {
		return fmt.Errorf("field count does not match declaration")
	}
	for index := 0; index < fields.NumFields(); index++ {
		field := fields.Field(index)
		shape, ok := expected[field.Name()]
		if !field.Exported() || field.Embedded() || !ok {
			return fmt.Errorf("field %q has no explicit mapping", field.Name())
		}
		value := types.Unalias(field.Type())
		if shape.nullable {
			pointer, ok := value.(*types.Pointer)
			if !ok {
				return fmt.Errorf("field %q type or nullability does not match declaration", field.Name())
			}
			value = pointer.Elem()
		}
		if !matchesScalarGoType(value, shape.kind) {
			return fmt.Errorf("field %q type or nullability does not match declaration", field.Name())
		}
	}
	return nil
}

func exportedStruct(value types.Type) (*types.Named, error) {
	named, ok := types.Unalias(value).(*types.Named)
	if !ok || named.Obj().Pkg() == nil || !named.Obj().Exported() || named.TypeArgs().Len() != 0 {
		return nil, fmt.Errorf("expected an exported named struct")
	}
	if _, ok := named.Underlying().(*types.Struct); !ok {
		return nil, fmt.Errorf("expected an exported named struct")
	}
	return named, nil
}

func isContextType(value types.Type) bool {
	named, ok := types.Unalias(value).(*types.Named)
	return ok && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == "context" && named.Obj().Name() == "Context"
}

func matchesScalarGoType(value types.Type, kind declaration.ScalarType) bool {
	var want types.Type
	switch kind {
	case declaration.TypeBool:
		want = types.Typ[types.Bool]
	case declaration.TypeBytes:
		want = types.NewSlice(types.Typ[types.Uint8])
	case declaration.TypeFloat64:
		want = types.Typ[types.Float64]
	case declaration.TypeInt64:
		want = types.Typ[types.Int64]
	case declaration.TypeUint64:
		want = types.Typ[types.Uint64]
	case declaration.TypeUUID:
		want = types.NewArray(types.Typ[types.Uint8], 16)
	case declaration.TypeTimestamp:
		named, ok := types.Unalias(value).(*types.Named)
		return ok && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == "time" && named.Obj().Name() == "Time"
	case declaration.TypeString:
		want = types.Typ[types.String]
	default:
		return false
	}
	return types.Identical(types.Unalias(value), want)
}
