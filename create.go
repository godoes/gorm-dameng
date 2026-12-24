package dameng

import (
	"database/sql"
	"database/sql/driver"
	"reflect"
	"strconv"
	"strings"

	dm "github.com/godoes/gorm-dameng/dm8"
	"gorm.io/gorm"
	"gorm.io/gorm/callbacks"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"
)

//goland:noinspection GoUnusedType
type multiRows struct {
	Val any
}

func (a *multiRows) Value() (driver.Value, error) {
	return a.Val, nil
}

func Create(db *gorm.DB) {
	if db.Error != nil {
		return
	}

	if db.Statement.Schema != nil && !db.Statement.Unscoped {
		for _, c := range db.Statement.Schema.CreateClauses {
			db.Statement.AddClause(c)
		}
	}

	var onConflict clause.OnConflict
	var hasConflict bool
	var rowCount int64
	if db.Statement.SQL.String() == "" {
		var (
			values = callbacks.ConvertToCreateValues(db.Statement)
			c      = db.Statement.Clauses["ON CONFLICT"]
		)
		onConflict, hasConflict = c.Expression.(clause.OnConflict)

		gormMode := db.Statement.Config.Dialector.(*Dialector).GormMode
		//upsert兼容处理
		if gormMode == 1 || gormMode == 2 {

			if db.Statement.Schema != nil {
				if field := db.Statement.Schema.PrioritizedPrimaryField; field != nil && field.AutoIncrement {
					setIdentityInsert := initSetIdentity(db, field)

					if setIdentityInsert && !db.DryRun && db.Error == nil {
						var identityOnSql string
						//尝试执行ON语句
						setIdentityInsert, identityOnSql = setIdentityOn(db)

						//如果真实存在自增列，需要执行OFF语句
						if setIdentityInsert {
							defer setIdentityOff(db, identityOnSql)
						}
					}
				}
			}
			//构建upsert语句
			Upsert(gormMode, db, onConflict, values)
			rowCount = int64(len(values.Values))
			hasConflict = false
		} else {
			if hasConflict {
				if onConflict.Columns == nil {
					// 没有指定冲突列，merge into语句就无法构造
					hasConflict = false
				} else {
					hasConflict = true
				}
				//if db.Statement.Schema == nil {
				//	// 无模型，直接指定Table
				//	hasConflict = true
				//} else if len(db.Statement.Schema.PrimaryFields) > 0 {
				//	columnsMap := map[string]bool{}
				//	for _, column := range values.Columns {
				//		columnsMap[column.Name] = true
				//	}
				//
				//	for _, field := range db.Statement.Schema.PrimaryFields {
				//		if _, ok := columnsMap[field.DBName]; !ok {
				//			hasConflict = false
				//		}
				//	}
				//} else {
				//	hasConflict = false
				//}
			}

			if hasConflict {
				MergeCreate(db, onConflict, values)
			} else {
				if db.Statement.Schema != nil {
					if field := db.Statement.Schema.PrioritizedPrimaryField; field != nil && field.AutoIncrement {
						setIdentityInsert := initSetIdentity(db, field)

						if setIdentityInsert && !db.DryRun && db.Error == nil {
							var identityOnSql string
							//尝试执行ON语句
							setIdentityInsert, identityOnSql = setIdentityOn(db)

							//如果真实存在自增列，需要执行OFF语句
							if setIdentityInsert {
								defer setIdentityOff(db, identityOnSql)
							}
						}
					}
				}

				//拼写insert语句
				db.Statement.AddClauseIfNotExists(clause.Insert{})
				normalInsert(db, values)
			}
		}
	}

	if !db.DryRun && db.Error == nil {
		var (
			rows           *sql.Rows
			result         sql.Result
			err            error
			updateInsertID bool  // 是否需要更新主键自增列
			insertID       int64 // 主键自增列最新值
		)
		if hasConflict {
			rows, err = db.Statement.ConnPool.QueryContext(db.Statement.Context, db.Statement.SQL.String(), db.Statement.Vars...)
			if db.AddError(err) != nil {
				return
			}
			defer func(rows *sql.Rows) {
				_ = rows.Close()
			}(rows)
			if rows.Next() {
				_ = rows.Scan(&insertID)
				if insertID > 0 {
					updateInsertID = true
				}
			}
		} else {
			result, err = db.Statement.ConnPool.ExecContext(db.Statement.Context, db.Statement.SQL.String(), db.Statement.Vars...)
			if db.AddError(err) != nil {
				return
			}
			if db.Statement.Config.Dialector.(*Dialector).GormMode == 1 {
				db.RowsAffected = rowCount
			} else {
				db.RowsAffected, _ = result.RowsAffected()
			}
			if db.RowsAffected != 0 && db.Statement.Schema != nil &&
				db.Statement.Schema.PrioritizedPrimaryField != nil &&
				db.Statement.Schema.PrioritizedPrimaryField.HasDefaultValue {
				insertID, err = result.LastInsertId()
				insertOk := err == nil && insertID > 0
				if !insertOk {
					_ = db.AddError(err)
					return
				}
				updateInsertID = true
			}
		}

		if !updateInsertID {
			return
		}
		// map insert support return increment id
		// https://github.com/go-gorm/gorm/pull/6662
		var pkFieldName = "@id"
		if db.Statement.Schema != nil {
			if db.Statement.Schema.PrioritizedPrimaryField == nil || !db.Statement.Schema.PrioritizedPrimaryField.HasDefaultValue {
				return
			}
			pkFieldName = db.Statement.Schema.PrioritizedPrimaryField.DBName
		}
		// append @id column with value for auto-increment primary key
		// the @id value is correct, when: 1. without setting auto-increment primary key, 2. database AutoIncrementIncrement = 1
		switch values := db.Statement.Dest.(type) {
		case map[string]any:
			values[pkFieldName] = insertID
		case *map[string]any:
			(*values)[pkFieldName] = insertID
		case []map[string]any, *[]map[string]any:
			mapValues, ok := values.([]map[string]any)
			if !ok {
				if v, ok := values.(*[]map[string]any); ok {
					if *v != nil {
						mapValues = *v
					}
				}
			}
			// if config.LastInsertIDReversed {
			insertID -= int64(len(mapValues)-1) * schema.DefaultAutoIncrementIncrement
			// }
			for _, mapValue := range mapValues {
				if mapValue != nil {
					mapValue[pkFieldName] = insertID
				}
				insertID += schema.DefaultAutoIncrementIncrement
			}
		default:
			switch db.Statement.ReflectValue.Kind() {
			case reflect.Slice, reflect.Array:
				//if config.LastInsertIDReversed {
				for i := db.Statement.ReflectValue.Len() - 1; i >= 0; i-- {
					rv := db.Statement.ReflectValue.Index(i)
					if reflect.Indirect(rv).Kind() != reflect.Struct {
						break
					}

					_, isZero := db.Statement.Schema.PrioritizedPrimaryField.ValueOf(db.Statement.Context, rv)
					if isZero {
						_ = db.AddError(db.Statement.Schema.PrioritizedPrimaryField.Set(db.Statement.Context, rv, insertID))
						insertID -= db.Statement.Schema.PrioritizedPrimaryField.AutoIncrementIncrement
					}
				}
				//} else {
				//	for i := 0; i < db.Statement.ReflectValue.Len(); i++ {
				//		rv := db.Statement.ReflectValue.Index(i)
				//		if reflect.Indirect(rv).Kind() != reflect.Struct {
				//			break
				//		}
				//
				//		if _, isZero := db.Statement.Schema.PrioritizedPrimaryField.ValueOf(db.Statement.Context, rv); isZero {
				//			db.AddError(db.Statement.Schema.PrioritizedPrimaryField.Set(db.Statement.Context, rv, insertID))
				//			insertID += db.Statement.Schema.PrioritizedPrimaryField.AutoIncrementIncrement
				//		}
				//	}
				//}
			case reflect.Struct:
				_, isZero := db.Statement.Schema.PrioritizedPrimaryField.ValueOf(db.Statement.Context, db.Statement.ReflectValue)
				if isZero {
					_ = db.AddError(db.Statement.Schema.PrioritizedPrimaryField.Set(db.Statement.Context, db.Statement.ReflectValue, insertID))
				}
			default:
			}
		}
	}
}

func initSetIdentity(db *gorm.DB, field *schema.Field) bool {
	setIdentityInsert := false
	switch db.Statement.ReflectValue.Kind() {
	case reflect.Struct:
		_, isZero := field.ValueOf(db.Statement.Context, db.Statement.ReflectValue)
		setIdentityInsert = !isZero
	case reflect.Slice, reflect.Array:
		for i := 0; i < db.Statement.ReflectValue.Len(); {
			obj := db.Statement.ReflectValue.Index(i)
			if reflect.Indirect(obj).Kind() == reflect.Struct {
				_, isZero := field.ValueOf(db.Statement.Context, db.Statement.ReflectValue.Index(i))
				setIdentityInsert = !isZero
			}
			break
		}
	default:
	}
	return setIdentityInsert
}

func setIdentityOn(db *gorm.DB) (bool, string) {
	db.Statement.SQL.Reset()
	_, _ = db.Statement.WriteString("SET IDENTITY_INSERT ")
	db.Statement.WriteQuoted(getTableName(db.Statement))
	_, _ = db.Statement.WriteString(" ON;")
	_, err := db.Statement.ConnPool.ExecContext(db.Statement.Context, db.Statement.SQL.String(), db.Statement.Vars...)
	if db.AddError(err) != nil {
		if err.(*dm.DmError).ErrCode == -2717 {
			//bug676758 表中不存在自增列，修改相关标识
			db.Statement.Schema.PrioritizedPrimaryField.AutoIncrement = false
			db.Error = nil
			return false, ""
		}
	}
	return true, db.Statement.SQL.String()
}

func setIdentityOff(db *gorm.DB, identityOnSql string) {
	mainSql := db.Statement.SQL.String()
	db.Statement.SQL.Reset()
	_, _ = db.Statement.WriteString("SET IDENTITY_INSERT ")
	db.Statement.WriteQuoted(getTableName(db.Statement))
	_, _ = db.Statement.WriteString(" OFF;")
	_, _ = db.Statement.ConnPool.ExecContext(db.Statement.Context, db.Statement.SQL.String(), db.Statement.Vars...)
	identityOffSql := db.Statement.SQL.String()
	//重置真实的insert/upsert语句
	db.Statement.SQL.Reset()
	//包含所有sql，用于最终记录
	_, _ = db.Statement.WriteString(identityOnSql + "\n" + mainSql + "\n" + identityOffSql)
}

// Upsert 基于 gormMode 构造 upsert 语法，1：MySQL 2：pg
//   - 兼容 mysql on duplicate key update 语法
//   - 兼容 pg on conflict do update 用法
func Upsert(gormMode int, db *gorm.DB, onConflict clause.OnConflict, values clause.Values) {
	rowCount := int64(len(values.Values))

	upsertFlag := true
	// todo 普通insert语句
	if !(onConflict.UpdateAll || len(onConflict.DoUpdates) > 0) {
		normalInsert(db, values)
		upsertFlag = false
	}

	//upsert语句块拼接
	if upsertFlag {
		db.Statement.SQL.Reset()
		var schemaName = ""
		var tableName = getTableName(db.Statement)
		//用户通过db.Table(xxx.xxx)指定schema.TableName
		if strings.Contains(tableName, ".") {
			var pattern = strings.Split(tableName, ".")
			if len(pattern) == 2 {
				//获取schemaName和tableName,并去掉schemaName可能存在的开头结尾双引号
				schemaName = strings.Trim(pattern[0], "\"")
				tableName = pattern[1]
			}
		}
		// 去掉tableName可能存在的开头结尾双引号
		tableName = strings.Trim(tableName, "\"")
		_, _ = db.Statement.WriteString("/*DMGORM-UPSERT*/DECLARE ")
		for i := 0; i < int(rowCount); i++ {
			for _, columnName := range values.Columns {
				_, _ = db.Statement.WriteString(appendVariableName(columnName.Name, strconv.Itoa(i)) + " ")
				//拼接用户定义的schema
				appendCustomSchema(schemaName, db)
				db.Statement.WriteQuoted(tableName)
				_ = db.Statement.WriteByte('.')
				db.Statement.WriteQuoted(columnName.Name)
				_, _ = db.Statement.WriteString("%TYPE := ?")
				_ = db.Statement.WriteByte(';')
			}
			BindVar(db.Statement, values.Values[i])
			// 冲突时指定更新列
			if len(onConflict.DoUpdates) > 0 {
				for _, conflictName := range onConflict.DoUpdates {
					_, _ = db.Statement.WriteString(appendVariableName(conflictName.Column.Name, strconv.Itoa(i)) + "_UPDATE ")
					appendCustomSchema(schemaName, db)
					db.Statement.WriteQuoted(tableName)
					_ = db.Statement.WriteByte('.')
					db.Statement.WriteQuoted(conflictName.Column.Name)
					if _, ok := conflictName.Value.(clause.Column); !ok {
						_, _ = db.Statement.WriteString("%TYPE := ?")
						BindVar(db.Statement, conflictName.Value)
					} else {
						_, _ = db.Statement.WriteString("%TYPE := ")
						_, _ = db.Statement.WriteString(appendVariableName(conflictName.Column.Name, strconv.Itoa(i)))
					}
					_ = db.Statement.WriteByte(';')
				}
			}
		}
		//定义变量,判断是否全部走insert逻辑,否则不回填id
		_, _ = db.Statement.WriteString(" v_upsert_flag TINYINT := 1; ")
		_, _ = db.Statement.WriteString(" TYPE emp_tab IS TABLE OF VARCHAR2; ")
		//pg兼容模式，指定冲突列
		if gormMode == 2 && len(onConflict.Columns) > 0 {
			_, _ = db.Statement.WriteString(` v_columns emp_tab := emp_tab(`)
			for i, v := range onConflict.Columns {
				_, _ = db.Statement.WriteString(" '" + v.Name + "' ")
				if i < len(onConflict.Columns)-1 {
					_, _ = db.Statement.WriteString(", ")
				}
			}
			_, _ = db.Statement.WriteString(`); v_diff1 emp_tab; v_diff2 emp_tab; `)
		}

		for i := 0; i < int(rowCount); i++ {
			rowIndex := strconv.Itoa(i)
			_, _ = db.Statement.WriteString("v_emp_data" + rowIndex + " emp_tab; ")
			_, _ = db.Statement.WriteString("v_sql_update" + rowIndex)
			_, _ = db.Statement.WriteString(" VARCHAR2(32767) := 'DECLARE ")

			for _, columnName := range values.Columns {
				//内部sql变量，重命名，防止与上面变量重名
				_, _ = db.Statement.WriteString(strings.ToUpper(columnName.Name) + "X ")
				//拼接用户定义的schema
				appendCustomSchema(schemaName, db)
				db.Statement.WriteQuoted(tableName)
				_ = db.Statement.WriteByte('.')
				db.Statement.WriteQuoted(columnName.Name)
				_, _ = db.Statement.WriteString("%TYPE := :")
				_, _ = db.Statement.WriteString(appendVariableName(columnName.Name, rowIndex))
				_, _ = db.Statement.WriteString("; ")
			}
			_, _ = db.Statement.WriteString("BEGIN UPDATE ")
			//拼接用户定义的schema
			appendCustomSchema(schemaName, db)
			db.Statement.WriteQuoted(tableName)
			_, _ = db.Statement.WriteString(" SET ")

			//更新所有的列
			if onConflict.UpdateAll {
				for idx, columnName := range values.Columns {
					if idx > 0 {
						_, _ = db.Statement.WriteString(", ")
					}
					db.Statement.WriteQuoted(columnName.Name)
					_, _ = db.Statement.WriteString(" = :")
					_, _ = db.Statement.WriteString(appendVariableName(columnName.Name, rowIndex))
				}
			} else if len(onConflict.DoUpdates) > 0 {
				//更新部分列
				for idx, conflictName := range onConflict.DoUpdates {
					if idx > 0 {
						_, _ = db.Statement.WriteString(", ")
					}
					db.Statement.WriteQuoted(conflictName.Column.Name)
					_, _ = db.Statement.WriteString(" = :")
					_, _ = db.Statement.WriteString(appendVariableName(conflictName.Column.Name, rowIndex) + "_UPDATE")
				}
			} else {
				//todo 普通insert情况, 不应该进入这里, 报错
			}
			_, _ = db.Statement.WriteString(` WHERE ';`)
			_, _ = db.Statement.WriteString(` v_condition` + rowIndex + ` VARCHAR2(32767) := '';`)
			_, _ = db.Statement.WriteString(` v_index_name` + rowIndex + ` VARCHAR2(32767);`)
		}

		_, _ = db.Statement.WriteString(` BEGIN `)

		//多行upsert语句核心
		for i := 0; i < int(rowCount); i++ {
			_, _ = db.Statement.WriteString(` BEGIN `)
			rowIndex := strconv.Itoa(i)
			_, _ = db.Statement.WriteString(` EXECUTE IMMEDIATE 'INSERT INTO `)

			//拼接用户定义的schema
			appendCustomSchema(schemaName, db)
			db.Statement.WriteQuoted(tableName)
			_, _ = db.Statement.WriteString(" (")
			for idx, columnName := range values.Columns {
				if idx > 0 {
					_, _ = db.Statement.WriteString(", ")
				}
				db.Statement.WriteQuoted(columnName.Name)
			}
			_, _ = db.Statement.WriteString(") VALUES(")
			for idx, columnName := range values.Columns {
				if idx > 0 {
					_, _ = db.Statement.WriteString(", ")
				}
				_ = db.Statement.WriteByte(':')
				_, _ = db.Statement.WriteString(appendVariableName(columnName.Name, rowIndex))
			}
			_, _ = db.Statement.WriteString(");' USING ")
			for idx, columnName := range values.Columns {
				if idx > 0 {
					_, _ = db.Statement.WriteString(", ")
				}
				_, _ = db.Statement.WriteString(appendVariableName(columnName.Name, rowIndex))
			}
			_, _ = db.Statement.WriteString(`; `)

			_, _ = db.Statement.WriteString(`EXCEPTION WHEN DUP_VAL_ON_INDEX THEN `)
			_, _ = db.Statement.WriteString("v_upsert_flag := 0;")
			_, _ = db.Statement.WriteString(`v_index_name` + rowIndex + ` := (SELECT SUBSTR(SQLERRM, INSTR(SQLERRM, '[', -1, 1) + 1, INSTR(SQLERRM, ']', -1, 1) - INSTR(SQLERRM, '[', -1, 1) - 1));
		 SELECT COLS.NAME
		 BULK COLLECT INTO v_emp_data` + rowIndex)
			_, _ = db.Statement.WriteString(` from 
		 SYSCOLUMNS COLS, 
         SYSCONS CONS, 
         SYSINDEXES INDS WHERE CONS.ID = (select ID from SYSOBJECTS WHERE NAME = v_index_name` + rowIndex)
			//pg兼容 && 给定约束名称, 主键约束需要拼接constraint
			if gormMode == 2 && len(onConflict.OnConstraint) > 0 {
				_, _ = db.Statement.WriteString(` AND NAME = '` + onConflict.OnConstraint + `' `)
			}

			//根据schemaName查询cons.ID, cols.ID,不存在schemaName时，使用当前模式CURRENT_SCHID()
			if schemaName == "" {
				_, _ = db.Statement.WriteString(" AND SCHID = CURRENT_SCHID()) ")
				_, _ = db.Statement.WriteString(`AND COLS.ID = (select ID from SYSOBJECTS WHERE SCHID = CURRENT_SCHID() AND name = `)
			} else {
				_, _ = db.Statement.WriteString(" AND SCHID = (SELECT ID FROM SYSOBJECTS WHERE TYPE$='SCH' AND NAME = '")
				_, _ = db.Statement.WriteString(schemaName + "')) ")
				_, _ = db.Statement.WriteString(`AND COLS.ID = (select ID from SYSOBJECTS WHERE SCHID = (SELECT ID FROM SYSOBJECTS WHERE TYPE$='SCH' AND NAME = '`)
				_, _ = db.Statement.WriteString(schemaName + "') ")
				_, _ = db.Statement.WriteString(`AND name = `)
			}
			_, _ = db.Statement.WriteString("'" + tableName + "'")
			_, _ = db.Statement.WriteString(`)
         AND INDS.ID = CONS.INDEXID AND SF_COL_IS_IDX_KEY(INDS.KEYNUM, INDS.KEYINFO, COLS.COLID)= 1
         union
         SELECT c.column_name AS NAME  FROM user_indexes i JOIN USER_IND_COLUMNS c 
         on i.index_name = c.index_name where i.index_name = v_index_name` + rowIndex + " ")
			//pg兼容 && 给定约束名称, 唯一性约束需要拼接constraint
			if gormMode == 2 && len(onConflict.OnConstraint) > 0 {
				_, _ = db.Statement.WriteString(`AND i.index_name = '` + onConflict.OnConstraint + `' `)
			}
			_, _ = db.Statement.WriteString(`AND i.UNIQUENESS = 'UNIQUE' AND i.STATUS = 'VALID' AND i.TABLE_NAME = `)
			_, _ = db.Statement.WriteString("'" + tableName + "'")
			_, _ = db.Statement.WriteString(` AND I.TABLE_OWNER = `)
			// 基于schemaName来填充 (用户指定schemaName,直接使用,否则使用当前模式名)
			if schemaName == "" {
				_, _ = db.Statement.WriteString(`(SELECT SYS_CONTEXT('USERENV', 'CURRENT_SCHEMA') FROM DUAL);`)
			} else {
				_, _ = db.Statement.WriteString("'" + schemaName + "';")
			}

			if gormMode == 2 && len(onConflict.Columns) > 0 {
				// 通过multiset except语法，比较冲突列，是否一致
				_, _ = db.Statement.WriteString(`BEGIN v_diff1 := v_emp_data` + rowIndex + ` multiset except v_columns; v_diff2 := v_columns multiset except v_emp_data` + rowIndex + `; `)
				//冲突列不完全匹配,报错
				_, _ = db.Statement.WriteString(`if v_diff1.COUNT > 0 OR v_diff2.COUNT > 0 THEN RAISE; END IF; END;`)
			}

			_, _ = db.Statement.WriteString(`FOR i IN 1..v_emp_data` + rowIndex + `.COUNT LOOP
        	v_condition` + rowIndex + `:= v_condition` + rowIndex + ` || ' "' || v_emp_data` + rowIndex + `(i) ||'" = :'|| UPPER(v_emp_data` + rowIndex + `(i)) || '_` + rowIndex + ` AND ';
         END LOOP;
         v_condition` + rowIndex + ` := v_condition` + rowIndex)
			//pg兼容模式下，才需要拼接where条件
			if gormMode == 2 {
				//where条件
				appendWhereCondition(db, onConflict.Where)
				//targetWhere条件
				appendWhereCondition(db, onConflict.TargetWhere)
			}
			_, _ = db.Statement.WriteString(` || '1 = ' || IF(v_emp_data0.COUNT = 0, 0, 1) || '; END;' ;
         v_sql_update` + rowIndex + ` := ` + `v_sql_update` + rowIndex + ` || ' ' || v_condition` + rowIndex + `;
         EXECUTE IMMEDIATE v_sql_update` + rowIndex + ` using `)
			for idx, columnName := range values.Columns {
				if idx > 0 {
					_, _ = db.Statement.WriteString(", ")
				}
				_, _ = db.Statement.WriteString(appendVariableName(columnName.Name, rowIndex))
			}
			if len(onConflict.DoUpdates) > 0 {
				for _, conflictName := range onConflict.DoUpdates {
					_, _ = db.Statement.WriteString(", ")
					_, _ = db.Statement.WriteString(appendVariableName(conflictName.Column.Name, rowIndex) + "_UPDATE")
				}
			}
			_, _ = db.Statement.WriteString(`;
	WHEN OTHERS THEN
		RAISE;
	END;`)
		}

		// 根据schemaName和tableName, 构建下方SQL
		var schemaTabName = tableName
		if schemaName != "" {
			schemaTabName = schemaName + "." + schemaTabName
		}

		//根据v_upsert_flag来决定是否回填id
		//存在没有自增列的表，忽略特殊报错-7019
		_, _ = db.Statement.WriteString(`BEGIN
   IF v_upsert_flag = 1 THEN
	BEGIN
   	SELECT IDENT_CURRENT('` + schemaTabName + `') from dual;
	EXCEPTION WHEN OTHERS THEN IF SQLCODE = -7019 THEN NULL; ELSE RAISE; END IF;
	END;
   	END IF;
END;
`)

		_, _ = db.Statement.WriteString("END;")

		// BindVar(db.Statement, values.Values)
	}
}

func appendWhereCondition(db *gorm.DB, where clause.Where) {
	if len(where.Exprs) > 0 {
		_, _ = db.Statement.WriteString(` || ' `)
		where.Build(db.Statement)
		_, _ = db.Statement.WriteString(` AND '`)
	}
}

func appendCustomSchema(schemaName string, db *gorm.DB) {
	//存在用户自定义的schema才拼接
	if len(schemaName) > 0 {
		db.Statement.WriteQuoted(schemaName)
		_, _ = db.Statement.WriteString(".")
	}
}

func normalInsert(db *gorm.DB, values clause.Values) {
	db.Statement.SQL.Reset()
	_, _ = db.Statement.WriteString("INSERT INTO ")
	db.Statement.WriteQuoted(getTableName(db.Statement))
	db.Statement.AddClause(values)
	if values, ok := db.Statement.Clauses["VALUES"].Expression.(clause.Values); ok {
		if len(values.Columns) > 0 {
			_, _ = db.Statement.WriteString(" (")
			for idx, column := range values.Columns {
				if idx > 0 {
					_ = db.Statement.WriteByte(',')
				}
				db.Statement.WriteQuoted(column)
			}
			_ = db.Statement.WriteByte(')')

			//outputInserted(db)

			_, _ = db.Statement.WriteString(" VALUES ")

			for idx, value := range values.Values {
				if idx > 0 {
					_ = db.Statement.WriteByte(',')
				}

				_ = db.Statement.WriteByte('(')
				db.Statement.AddVar(db.Statement, value...)
				_ = db.Statement.WriteByte(')')
			}

			_, _ = db.Statement.WriteString(";")
		} else {
			_, _ = db.Statement.WriteString("DEFAULT VALUES")
		}
	}
}

func getTableName(stmt *gorm.Statement) string {
	if stmt.TableExpr != nil {
		return stmt.TableExpr.SQL
	}
	return stmt.Table
}

// 所有变量定义都在一起，后缀加上_rowIndex区分不同的行
func appendVariableName(columnName string, rowIndex string) string {
	return strings.ToUpper(columnName) + "_" + rowIndex
}

func MergeCreate(db *gorm.DB, onConflict clause.OnConflict, values clause.Values) {
	_, _ = db.Statement.WriteString("MERGE INTO ")
	db.Statement.WriteQuoted(getTableName(db.Statement))
	_, _ = db.Statement.WriteString(" USING (")
	for idx, value := range values.Values {
		if idx > 0 {
			_, _ = db.Statement.WriteString(" UNION ALL ")
		}

		_, _ = db.Statement.WriteString("SELECT ")
		db.Statement.AddVar(db.Statement, value...)
		_, _ = db.Statement.WriteString(" FROM DUAL")
	}

	_, _ = db.Statement.WriteString(`) AS "excluded" (`)
	for idx, column := range values.Columns {
		if idx > 0 {
			_ = db.Statement.WriteByte(',')
		}
		db.Statement.WriteQuoted(column.Name)
	}
	_, _ = db.Statement.WriteString(") ON ")

	var where clause.Where
	var whereFields []string
	if len(onConflict.Columns) > 0 {
		for _, column := range onConflict.Columns {
			whereFields = append(whereFields, column.Name)
		}
	} else {
		for _, field := range db.Statement.Schema.PrimaryFields {
			whereFields = append(whereFields, field.DBName)
		}
	}
	for _, field := range whereFields {
		where.Exprs = append(where.Exprs, clause.Eq{
			Column: clause.Column{Table: getTableName(db.Statement), Name: field},
			Value:  clause.Column{Table: "excluded", Name: field},
		})
	}
	where.Build(db.Statement)

	if len(onConflict.DoUpdates) > 0 {
		// 将UPDATE子句中出现在关联条件中的列去除（即上面的ON子句），否则会报错：-4064:不能更新关联条件中的列
		var withoutOnColumns = make([]clause.Assignment, 0, len(onConflict.DoUpdates))
	a:
		for _, assignment := range onConflict.DoUpdates {
			if db.Statement.Schema == nil {
				for _, col := range onConflict.Columns {
					if assignment.Column.Name == col.Name {
						continue a
					}
				}
			} else {
				for _, field := range db.Statement.Schema.PrimaryFields {
					if assignment.Column.Name == field.DBName {
						continue a
					}
				}
			}
			withoutOnColumns = append(withoutOnColumns, assignment)
		}
		onConflict.DoUpdates = withoutOnColumns
		if len(onConflict.DoUpdates) > 0 {
			_, _ = db.Statement.WriteString(" WHEN MATCHED THEN UPDATE SET ")
			onConflict.DoUpdates.Build(db.Statement)
		}
	}

	_, _ = db.Statement.WriteString(" WHEN NOT MATCHED THEN INSERT (")

	written := false
	for _, column := range values.Columns {
		if db.Statement.Schema == nil || db.Statement.Schema.PrioritizedPrimaryField == nil || !db.Statement.Schema.PrioritizedPrimaryField.AutoIncrement || db.Statement.Schema.PrioritizedPrimaryField.DBName != column.Name {
			if written {
				_ = db.Statement.WriteByte(',')
			}
			written = true
			db.Statement.WriteQuoted(column.Name)
		}
	}

	_, _ = db.Statement.WriteString(") VALUES (")

	written = false
	for _, column := range values.Columns {
		if db.Statement.Schema == nil || db.Statement.Schema.PrioritizedPrimaryField == nil || !db.Statement.Schema.PrioritizedPrimaryField.AutoIncrement || db.Statement.Schema.PrioritizedPrimaryField.DBName != column.Name {
			if written {
				_ = db.Statement.WriteByte(',')
			}
			written = true
			db.Statement.WriteQuoted(clause.Column{
				Table: "excluded",
				Name:  column.Name,
			})
		}
	}

	_, _ = db.Statement.WriteString(")")
	//outputInserted(db)
	_, _ = db.Statement.WriteString(";")

	// merge into 语句插入的记录，无法通过LastInsertID获取
	if db.Statement.Schema != nil && db.Statement.Schema.PrioritizedPrimaryField != nil && db.Statement.Schema.PrioritizedPrimaryField.AutoIncrement {
		_, _ = db.Statement.WriteString("SELECT ")
		db.Statement.WriteQuoted(db.Statement.Schema.PrioritizedPrimaryField.DBName)
		_, _ = db.Statement.WriteString(" FROM ")
		db.Statement.WriteQuoted(getTableName(db.Statement))
		_, _ = db.Statement.WriteString(" ORDER BY ")
		db.Statement.WriteQuoted(db.Statement.Schema.PrioritizedPrimaryField.DBName)
		_, _ = db.Statement.WriteString(" DESC LIMIT 1;")
	}
}

func BindVar(stmt *gorm.Statement, vars ...any) {
	for _, v := range vars {
		switch v := v.(type) {
		case sql.NamedArg:
			stmt.Vars = append(stmt.Vars, v.Value)
		case clause.Column, clause.Table:
			continue
		case gorm.Valuer:
			reflectValue := reflect.ValueOf(v)
			if reflectValue.Kind() == reflect.Pointer && reflectValue.IsNil() {
				BindVar(stmt, nil)
			} else {
				BindVar(stmt, v.GormValue(stmt.Context, stmt.DB))
			}
		case clause.Interface:
			c := clause.Clause{Name: v.Name()}
			v.MergeClause(&c)
			c.Build(stmt)
		case clause.Expression:
			v.Build(stmt)
		case driver.Valuer:
			stmt.Vars = append(stmt.Vars, v)
		case []byte:
			stmt.Vars = append(stmt.Vars, v)
		case []any:
			if len(v) > 0 {
				BindVar(stmt, v...)
			} else {
				BindVar(stmt, nil)
			}
		default:
			switch rv := reflect.ValueOf(v); rv.Kind() {
			case reflect.Slice, reflect.Array:
				if rv.Len() == 0 {
					BindVar(stmt, nil)
				} else if rv.Type().Elem() == reflect.TypeOf(uint8(0)) {
					stmt.Vars = append(stmt.Vars, v)
				} else {
					for i := 0; i < rv.Len(); i++ {
						BindVar(stmt, rv.Index(i).Interface())
					}
				}
			default:
				stmt.Vars = append(stmt.Vars, v)
			}
		}
	}
}
